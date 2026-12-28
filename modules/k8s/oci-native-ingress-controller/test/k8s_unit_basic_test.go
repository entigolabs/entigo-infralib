package test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/entigolabs/entigo-infralib-test/env"
	"github.com/entigolabs/entigo-infralib-test/k8s"
	"github.com/entigolabs/entigo-infralib-test/random"
)

const (
	controllerNamespace = "native-ingress-controller-system"
	controllerName      = "oci.oraclecloud.com/native-ingress-controller"
)

func TestOciNativeIngressController(t *testing.T) {
	env.Run(t, func(t *testing.T, e *env.Environment) {
		c := k8s.Connect(t, e)

		// The controller runs in a fixed namespace (native-ingress-controller-system, set by
		// values.yaml's fullnameOverride/deploymentNamespace), independent of wherever ArgoCD
		// places this Application - not the module's own app namespace.
		controller := c.WithNamespace(controllerNamespace)
		k8s.WaitUntilDeploymentAvailable(t, controller, "oci-native-ingress-controller", 20, 6*time.Second)

		deployment, err := k8s.ReadObjectFromFile(t, "./templates/deployment.yaml")
		require.NoError(t, err)
		_, err = k8s.CreateK8SDeployment(t, c, deployment)
		require.NoError(t, err, "Creating Deployment error")
		// Cleanups run even when an assertion stops the test, so a failed run leaves nothing
		// behind for the next one in the same namespace.
		t.Cleanup(func() { _ = k8s.DeleteK8SDeployment(t, c, deployment.GetName()) })

		service, err := k8s.ReadObjectFromFile(t, "./templates/service.yaml")
		require.NoError(t, err)
		_, err = k8s.CreateK8SService(t, c, service)
		require.NoError(t, err, "Creating Service error")
		t.Cleanup(func() { _ = k8s.DeleteK8SService(t, c, service.GetName()) })

		k8s.WaitUntilDeploymentAvailable(t, c, deployment.GetName(), 20, 6*time.Second)

		// A class exists only for a zone of its kind, so the classes vary with the environment's
		// domains: each one the controller serves must get its load balancer.
		clientset, err := c.Clientset()
		require.NoError(t, err)
		classList, err := clientset.NetworkingV1().IngressClasses().List(context.Background(), metav1.ListOptions{})
		require.NoError(t, err)
		var classes []string
		for _, class := range classList.Items {
			if class.Spec.Controller == controllerName {
				classes = append(classes, class.Name)
			}
		}
		require.NotEmpty(t, classes, "No ingress class of %s", controllerName)

		for _, class := range classes {
			t.Run(class, func(t *testing.T) {
				ingress, err := k8s.ReadObjectFromFile(t, "./templates/ingress.yaml")
				require.NoError(t, err)
				ingressName := fmt.Sprintf("%s-%s", c.Namespace, strings.ToLower(random.UniqueId()))
				ingress.SetName(ingressName)
				err = unstructured.SetNestedField(ingress.Object, class, "spec", "ingressClassName")
				require.NoError(t, err, "Setting class error")
				err = k8s.SetNestedSliceString(ingress.Object, 0, "host", fmt.Sprintf("%s.test", ingressName), "spec", "rules")
				require.NoError(t, err, "Setting host error")

				createdIngress, err := k8s.CreateK8SIngress(t, c, ingress)
				require.NoError(t, err, "Creating Ingress error")
				assert.NotNil(t, createdIngress, "Ingress is nil")
				t.Cleanup(func() { _ = k8s.DeleteK8SIngress(t, c, ingressName) })

				_, err = k8s.WaitUntilK8SIngressAvailable(t, c, ingressName, 60, 5*time.Second)
				require.NoError(t, err, "Ingress availability error - expected an OCI Load Balancer IP in status.loadBalancer.ingress[0].ip")

				err = k8s.DeleteK8SIngress(t, c, ingressName)
				require.NoError(t, err, "Deleting Ingress error")
				err = k8s.WaitUntilK8SIngressDeleted(t, c, ingressName, 40, 2*time.Second)
				require.NoError(t, err, "Ingress didn't get deleted")
			})
		}
	})
}
