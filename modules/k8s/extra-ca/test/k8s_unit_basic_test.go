package test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	kubernetesErrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/entigolabs/entigo-infralib-test/env"
	"github.com/entigolabs/entigo-infralib-test/k8s"
)

var (
	generatingPolicyGVR = schema.GroupVersionResource{Group: "policies.kyverno.io", Version: "v1", Resource: "generatingpolicies"}
	mutatingPolicyGVR   = schema.GroupVersionResource{Group: "policies.kyverno.io", Version: "v1", Resource: "mutatingpolicies"}
	configMapGVR        = schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}
	namespaceGVR        = schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}
	podGVR              = schema.GroupVersionResource{Version: "v1", Resource: "pods"}
)

func TestExtraCa(t *testing.T) {
	env.RunEach(t, map[string]env.TestFunc{
		"aws_biz":    testExistingNamespace,
		"aws_pri":    testNewNamespace,
		"azure_biz":  testExistingNamespace,
		"azure_pri":  testNewNamespace,
		"google_biz": testExistingNamespace,
		"google_pri": testNewNamespace,
		"oracle_biz": testExistingNamespace,
		"oracle_pri": testNewNamespace,
	})
}

// biz lists the default namespace, which exists before the module is installed.
func testExistingNamespace(t *testing.T, e *env.Environment) {
	c := k8s.Connect(t, e)
	waitUntilPoliciesReady(t, c)

	configMap, err := k8s.WaitUntilObjectAvailable(t, c, configMapGVR, "default", c.Namespace, nil, 30, 10*time.Second)
	require.NoError(t, err, "ConfigMap was not copied to the default namespace")
	require.Equal(t, []string{"letsencrypt-stg-root-x2"}, certificates(configMap), "ConfigMap must hold the one certificate of test/<env>.yaml")
}

// pri lists a namespace that the test creates, and checks a pod created there.
func testNewNamespace(t *testing.T, e *env.Environment) {
	c := k8s.Connect(t, e)
	waitUntilPoliciesReady(t, c)

	namespace := fmt.Sprintf("%s-test", c.Namespace)
	_, err := c.CreateObjectE(namespaceGVR, "", &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "Namespace",
		// platform-apis refuses a namespace without a zone
		"metadata": map[string]any{"name": namespace, "labels": map[string]any{"tenancy.entigo.com/zone": "infralib"}},
	}})
	if !kubernetesErrors.IsAlreadyExists(err) {
		require.NoError(t, err, "Creating namespace %s error", namespace)
	}
	t.Cleanup(func() {
		require.NoError(t, c.DeleteObjectE(namespaceGVR, "", namespace), "Deleting namespace %s error", namespace)
	})

	configMap, err := k8s.WaitUntilObjectAvailable(t, c, configMapGVR, namespace, c.Namespace, nil, 30, 10*time.Second)
	require.NoError(t, err, "ConfigMap was not copied to the new namespace %s", namespace)
	require.Equal(t, []string{"letsencrypt-stg-root-x1", "letsencrypt-stg-root-x2"}, certificates(configMap), "ConfigMap must hold both certificates of test/<env>.yaml")

	// The policy changes the pod when it is created; the pod does not have to start
	pod, err := c.CreateObjectE(podGVR, namespace, &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "Pod",
		"metadata":   map[string]any{"name": "trust"},
		"spec": map[string]any{
			"containers": []any{map[string]any{"name": "trust", "image": "registry.k8s.io/pause:3.10"}},
		},
	}})
	require.NoError(t, err, "Creating a pod in %s error", namespace)
	containers, _, _ := unstructured.NestedSlice(pod.Object, "spec", "containers")
	require.Len(t, containers, 1)
	mounts, _, _ := unstructured.NestedSlice(containers[0].(map[string]any), "volumeMounts")
	var mountPaths []string
	for _, mount := range mounts {
		mountPaths = append(mountPaths, mount.(map[string]any)["mountPath"].(string))
	}
	// One file per certificate, named after it
	require.Contains(t, mountPaths, "/usr/local/share/ca-certificates/letsencrypt-stg-root-x1", "pod created in %s", namespace)
	require.Contains(t, mountPaths, "/usr/local/share/ca-certificates/letsencrypt-stg-root-x2", "pod created in %s", namespace)
}

func waitUntilPoliciesReady(t *testing.T, c *k8s.Client) {
	_, err := k8s.WaitUntilObjectAvailable(t, c, generatingPolicyGVR, "", fmt.Sprintf("%s-copy", c.Namespace), isReady, 30, 10*time.Second)
	require.NoError(t, err, "GeneratingPolicy copy error")
	_, err = k8s.WaitUntilObjectAvailable(t, c, mutatingPolicyGVR, "", fmt.Sprintf("%s-mount", c.Namespace), isReady, 30, 10*time.Second)
	require.NoError(t, err, "MutatingPolicy mount error")
}

func isReady(object *unstructured.Unstructured) bool {
	ready, _, _ := unstructured.NestedBool(object.Object, "status", "conditionStatus", "ready")
	return ready
}

// certificates returns the sorted file names of the ConfigMap that hold a certificate.
func certificates(configMap *unstructured.Unstructured) []string {
	data, _, _ := unstructured.NestedStringMap(configMap.Object, "data")
	var names []string
	for name, value := range data {
		if strings.Contains(value, "-----BEGIN CERTIFICATE-----") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}
