package test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/entigolabs/entigo-infralib-test/env"
	"github.com/entigolabs/entigo-infralib-test/google"
	"github.com/entigolabs/entigo-infralib-test/k8s"
	"github.com/entigolabs/entigo-infralib-test/random"
)

func TestCrossplaneGoogle(t *testing.T) {
	env.Run(t, func(t *testing.T, e *env.Environment) {
		c := k8s.Connect(t, e)
		releaseName := c.Namespace

		_, err := k8s.WaitUntilDeploymentRuntimeConfigAvailable(t, c, releaseName, 60, 1*time.Second)
		require.NoError(t, err, "DeploymentRuntimeConfigAvailable error")

		_, err = k8s.WaitUntilProviderAvailable(t, c, "upbound-provider-family-gcp", 60, 6*time.Second)
		require.NoError(t, err, "upbound-provider-family-gcp error")
		_, err = k8s.WaitUntilProviderAvailable(t, c, "provider-gcp-cloudplatform", 60, 6*time.Second)
		require.NoError(t, err, "provider-gcp-cloudplatform")
		_, err = k8s.WaitUntilProviderAvailable(t, c, "provider-gcp-storage", 60, 6*time.Second)
		require.NoError(t, err, "provider-gcp-storage crd error")

		_, err = k8s.WaitUntilProviderConfigAvailable(t, c, schema.GroupVersionResource{Group: "gcp.upbound.io", Version: "v1beta1", Resource: "providerconfigs"}, releaseName, 60, 6*time.Second)
		require.NoError(t, err, "ProviderConfig crd error")

		_, err = k8s.WaitUntilProviderAvailable(t, c, "provider-gcp-container", 60, 6*time.Second)
		require.NoError(t, err, "provider-gcp-container error")
		for _, o := range []struct {
			resource schema.GroupVersionResource
			name     string
		}{
			{schema.GroupVersionResource{Group: "container.gcp.m.upbound.io", Version: "v1beta1", Resource: "clusters"}, "gke"},
			{schema.GroupVersionResource{Group: "container.gcp.m.upbound.io", Version: "v1beta1", Resource: "nodepools"}, "template"},
		} {
			_, err = k8s.WaitUntilNamespacedCrossplaneResourceAvailable(t, c, o.resource, o.name, 90, 4*time.Second)
			require.NoError(t, err, "Observer %s %s error", o.resource.Resource, o.name)
		}

		// Create cloud storage bucket
		bucketName := fmt.Sprintf("entigo-infralib-test-%s-crossplane-runn-main-%s", strings.ToLower(random.UniqueId()), e.Prefix)
		bucket, err := k8s.CreateK8SBucket(t, c, bucketName, "./templates/bucket.yaml")
		require.NoError(t, err, "Creating bucket error")
		assert.NotNil(t, bucket, "Bucket is nil")
		assert.Equal(t, bucketName, bucket.GetName(), "Bucket name is not equal")

		_, err = k8s.WaitUntilK8SBucketAvailable(t, c, bucketName, 30, 6*time.Second)
		if err != nil {
			_ = k8s.DeleteK8SBucket(t, c, bucketName)
		}
		require.NoError(t, err, "Bucket syncing error")

		err = google.WaitUntilBucketExists(t, bucketName, 30, 6*time.Second)
		if err != nil {
			_ = k8s.DeleteK8SBucket(t, c, bucketName)
		}
		require.NoError(t, err, "Cloud storage bucket creation error")

		err = k8s.DeleteK8SBucket(t, c, bucketName)
		require.NoError(t, err, "Deleting bucket error")

		err = google.WaitUntilBucketDeleted(t, bucketName, 10, 6*time.Second)
		require.NoError(t, err, "Cloud storage bucket deletion error")

		err = k8s.WaitUntilK8SBucketDeleted(t, c, bucketName, 12, 6*time.Second)
		require.NoError(t, err, "Bucket didn't get deleted")
	})
}
