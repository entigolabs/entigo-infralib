package test

import (
	"fmt"
	"maps"
	"slices"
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
	mutatingPolicyGVR = schema.GroupVersionResource{Group: "policies.kyverno.io", Version: "v1", Resource: "mutatingpolicies"}
	configMapGVR      = schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}
	namespaceGVR      = schema.GroupVersionResource{Version: "v1", Resource: "namespaces"}
	podGVR            = schema.GroupVersionResource{Version: "v1", Resource: "pods"}

	certificates = []string{"letsencrypt-stg-root-x1", "letsencrypt-stg-root-x2"}
)

func TestExtraCa(t *testing.T) {
	env.Run(t, func(t *testing.T, e *env.Environment) {
		c := k8s.Connect(t, e)

		// A pod created before the policy is ready gets no mounts
		_, err := k8s.WaitUntilObjectAvailable(t, c, mutatingPolicyGVR, "", fmt.Sprintf("%s-mount", c.Namespace), isReady, 30, 10*time.Second)
		require.NoError(t, err, "MutatingPolicy mount error")

		// default existed before the module was installed
		requireCopy(t, c, "default")

		namespace := fmt.Sprintf("%s-test", c.Namespace)
		_, err = c.CreateObjectE(namespaceGVR, "", &unstructured.Unstructured{Object: map[string]any{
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
		requireCopy(t, c, namespace)

		// The policy changes the pod when it is created; the pod does not have to start
		pod, err := c.CreateObjectE(podGVR, namespace, &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "v1",
			"kind":       "Pod",
			"metadata":   map[string]any{"generateName": "extra-ca-"},
			"spec": map[string]any{
				"containers": []any{map[string]any{"name": "pause", "image": "registry.k8s.io/pause:3.10"}},
			},
		}})
		require.NoError(t, err, "Creating a pod in %s error", namespace)
		containers, _, _ := unstructured.NestedSlice(pod.Object, "spec", "containers")
		mounts, _, _ := unstructured.NestedSlice(containers[0].(map[string]any), "volumeMounts")
		var mountPaths []string
		for _, mount := range mounts {
			mountPaths = append(mountPaths, mount.(map[string]any)["mountPath"].(string))
		}
		for _, certificate := range certificates {
			require.Contains(t, mountPaths, "/etc/ssl/certs/"+certificate, "pod created in %s", namespace)
		}
	})
}

// requireCopy waits for the module's ConfigMap in the namespace: one file per certificate, named after it.
func requireCopy(t *testing.T, c *k8s.Client, namespace string) {
	configMap, err := k8s.WaitUntilObjectAvailable(t, c, configMapGVR, namespace, c.Namespace, nil, 30, 10*time.Second)
	require.NoError(t, err, "ConfigMap was not copied to namespace %s", namespace)
	data, _, _ := unstructured.NestedStringMap(configMap.Object, "data")
	require.ElementsMatch(t, certificates, slices.Collect(maps.Keys(data)), "ConfigMap in %s", namespace)
}

func isReady(object *unstructured.Unstructured) bool {
	ready, _, _ := unstructured.NestedBool(object.Object, "status", "conditionStatus", "ready")
	return ready
}
