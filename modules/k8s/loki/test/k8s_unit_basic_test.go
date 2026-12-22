package test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/entigolabs/entigo-infralib-test/aws"
	"github.com/entigolabs/entigo-infralib-test/azure"
	"github.com/entigolabs/entigo-infralib-test/env"
	"github.com/entigolabs/entigo-infralib-test/google"
	"github.com/entigolabs/entigo-infralib-test/k8s"
	"github.com/entigolabs/entigo-infralib-test/oracle"
	"github.com/entigolabs/entigo-infralib-test/random"
)

func TestLoki(t *testing.T) {
	env.Run(t, func(t *testing.T, e *env.Environment) {
		c := k8s.Connect(t, e)

		require.NoError(t, k8s.WaitUntilDeploymentAvailableE(t, c, "loki-read", 20, 6*time.Second), "loki-read deployment error")
		require.NoError(t, k8s.WaitUntilDeploymentAvailableE(t, c, "loki-gateway", 20, 6*time.Second), "loki-gateway deployment error")
		require.NoError(t, k8s.WaitUntilPodAvailableE(t, c, "loki-write-0", 20, 6*time.Second), "loki-write-0 pod error")
		require.NoError(t, k8s.WaitUntilPodAvailableE(t, c, "loki-backend-0", 20, 6*time.Second), "loki-backend-0 pod error")

		// Loki itself has no login, so other namespaces must not get past the gateway. The first
		// check shows that Loki answers at all, without it the second one would prove nothing.
		require.NoError(t, checkPort3100(t, c, c.Namespace, "0"), "port 3100 must answer in Loki's own namespace")
		require.NoError(t, checkPort3100(t, c, "default", "28"), "port 3100 must be blocked from other namespaces")

		// Loki writes a cluster seed file to its store on startup, which proves the
		// pods can write to the bucket with their cloud identity.
		switch e.Cloud {
		case env.CloudAWS:
			bucket := fmt.Sprintf("%s-%s-%s-%s", e.Prefix, c.Namespace, aws.AccountID(t, e), e.MustRegion(t))
			require.NoError(t, aws.WaitUntilBucketFileAvailable(t, e.MustRegion(t), bucket, "loki_cluster_seed.json", 20, 6*time.Second), "File not found in AWS bucket")
		case env.CloudGoogle:
			require.NoError(t, google.WaitUntilBucketFileAvailable(t, fmt.Sprintf("%s-%s-logs", e.Prefix, c.Namespace), "loki_cluster_seed.json", 20, 6*time.Second), "File not found in Google bucket")
		case env.CloudAzure:
			account, err := k8s.RunKubectlAndGetOutputE(t, c, "get", "accounts.storage.azure.m.upbound.io", c.Namespace, "-o", `jsonpath={.metadata.annotations.crossplane\.io/external-name}`)
			require.NoError(t, err, "storage Account error")
			azure.WaitUntilBlobExists(t, azure.AccountNamed(account), fmt.Sprintf("%s-%s-logs", e.Prefix, c.Namespace), "loki_cluster_seed.json", 20, 6*time.Second)
		case env.CloudOracle:
			require.NoError(t, oracle.WaitUntilBucketFileAvailable(t, e.MustRegion(t), fmt.Sprintf("%s-%s", e.Prefix, c.Namespace), "loki_cluster_seed.json", 20, 6*time.Second), "File not found in Oracle bucket")
		}

		k8s.WaitUntilRouteReachable(t, c, "", routeRetries(e), 6*time.Second)
		if e.Prefix == "biz" {
			k8s.WaitUntilRouteAnswers(t, c, "", "/loki/api/v1/labels", "401", 20, 6*time.Second)
		}
	})
}

// checkPort3100 connects to loki-read from a pod in the given namespace and compares curl's exit code.
func checkPort3100(t *testing.T, c *k8s.Client, fromNamespace, exitCode string) error {
	job, err := k8s.ReadObjectFromFile(t, "./templates/port3100Job.yaml")
	if err != nil {
		return err
	}
	jobName := fmt.Sprintf("%s-port-3100-%s", c.Namespace, random.LowerId(4))
	job.SetName(jobName)
	// Loki's policies let only pods with these labels resolve names on Google.
	labels := map[string]string{"app.kubernetes.io/name": "loki", "app.kubernetes.io/instance": c.Namespace}
	if err = unstructured.SetNestedStringMap(job.Object, labels, "spec", "template", "metadata", "labels"); err != nil {
		return err
	}
	containers, _, err := unstructured.NestedSlice(job.Object, "spec", "template", "spec", "containers")
	if err != nil {
		return err
	}
	containers[0].(map[string]any)["env"] = []any{
		map[string]any{"name": "TARGET_HOST", "value": fmt.Sprintf("loki-read.%s", c.Namespace)},
		map[string]any{"name": "EXPECT_EXIT_CODE", "value": exitCode},
	}
	if err = unstructured.SetNestedSlice(job.Object, containers, "spec", "template", "spec", "containers"); err != nil {
		return err
	}

	from := c.WithNamespace(fromNamespace)
	if _, err = k8s.CreateObject(t, from, job, fromNamespace, k8s.Jobs); err != nil {
		return err
	}
	err = k8s.WaitUntilJobSucceedE(t, from, jobName, 40, 6*time.Second)
	logs, _ := k8s.RunKubectlAndGetOutputE(t, from, "logs", "job/"+jobName)
	t.Logf("Port 3100 from namespace %s:\n%s", fromNamespace, logs)
	_, _ = k8s.RunKubectlAndGetOutputE(t, from, "delete", "job", jobName, "--wait=false")
	return err
}

// Google and Azure gateways take long to program a new route.
func routeRetries(e *env.Environment) int {
	if e.Cloud == env.CloudGoogle || e.Cloud == env.CloudAzure {
		return 400
	}
	return 100
}
