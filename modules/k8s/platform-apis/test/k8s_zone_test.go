package test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	terrak8s "github.com/gruntwork-io/terratest/modules/k8s"
	"github.com/gruntwork-io/terratest/modules/retry"
	"github.com/stretchr/testify/require"
)

type testZones struct {
	prefix, domain, gateway, gatewayNamespace, serviceIngressClass string
	secretStoreWrite                                               bool
	// runs the node rollout test, which takes long enough to be run in one environment only
	rollout bool
	// the cloud the Zones run on; AWS when empty
	cloud cloud
	// overrides of the test charts' AWS defaults, left out of the chart values when empty
	imageRegistry, ingressClass, externalIngressClass string
	// the annotations of every Ingress; nil for the AWS ones
	ingressAnnotations map[string]string
}

type zoneApplicationData struct {
	Namespace, Prefix, Cloud string
}

func (z testZones) Prefix() string {
	return z.prefix
}

func (z testZones) Domain() string {
	return z.domain
}

func (z testZones) Gateway() string {
	return z.gateway
}

func (z testZones) GatewayNamespace() string {
	return z.gatewayNamespace
}

func (z testZones) ServiceIngressClass() string {
	return z.serviceIngressClass
}

func (z testZones) Cloud() cloud {
	if z.cloud == "" {
		return cloudAWS
	}
	return z.cloud
}

// Sidecars says whether a restricted namespace can run Istio sidecars. Azure runs Istio without its
// CNI plugin, so a sidecar brings an istio-init container that the restricted level rejects.
func (z testZones) Sidecars() bool {
	return z.Cloud() != cloudAzure
}

func (z testZones) ImageRegistry() string {
	return z.imageRegistry
}

func (z testZones) IngressClass() string {
	return z.ingressClass
}

func (z testZones) ExternalIngressClass() string {
	return z.externalIngressClass
}

// IngressAnnotations renders the annotations as JSON, which the charts read as YAML. AWS gets the
// annotations of its load balancer controller.
func (z testZones) IngressAnnotations() string {
	annotations := z.ingressAnnotations
	if annotations == nil {
		annotations = map[string]string{
			"alb.ingress.kubernetes.io/healthcheck-path": "/",
			"alb.ingress.kubernetes.io/listen-ports":     `[{"HTTP": 80}, {"HTTPS":443}]`,
			"alb.ingress.kubernetes.io/ssl-redirect":     "443",
		}
	}
	out, err := json.Marshal(annotations)
	if err != nil {
		panic(err)
	}
	return string(out)
}

func (z testZones) A() string {
	return fmt.Sprintf("%s%s", z.prefix, ZoneAName)
}

func (z testZones) B() string {
	return fmt.Sprintf("%s%s", z.prefix, ZoneBName)
}

func (z testZones) AApps() string {
	return fmt.Sprintf("%s-apps", z.A())
}

func (z testZones) BApps() string {
	return fmt.Sprintf("%s-apps", z.B())
}

func (z testZones) PoolA() string {
	return fmt.Sprintf("%s-%s", z.A(), ZoneAPool)
}

func (z testZones) PoolB() string {
	return fmt.Sprintf("%s-%s", z.B(), ZoneBPool)
}

func (z testZones) SecretStoreA() string {
	return fmt.Sprintf("zone-%s", z.A())
}

func (z testZones) RemoteKeyA() string {
	return fmt.Sprintf("%s%s", SecretStoreRemoteKeyPrefix, z.A())
}

func (z testZones) RemoteKeyB() string {
	return fmt.Sprintf("%s%s", SecretStoreRemoteKeyPrefix, z.B())
}

func (z testZones) RemoteKeyUntagged() string {
	return fmt.Sprintf("%s%suntagged", SecretStoreRemoteKeyPrefix, z.prefix)
}

func testZone(t *testing.T, ctx context.Context, cluster, argocd *terrak8s.KubectlOptions, z testZones) {
	if ctx.Err() != nil {
		return
	}
	testZoneApps(t, cluster, z)
	if t.Failed() {
		return
	}
	testZoneKyverno(t, cluster, z)
	testZoneRBAC(t, cluster, argocd, z)
	if t.Failed() {
		return
	}
	if !z.secretStoreWrite {
		t.Run("secret-store", func(t *testing.T) {
			t.Skip("the cluster-wide store of this environment is read-only, the fixtures cannot be pushed")
		})
		return
	}
	testZoneSecretStore(t, cluster, z)
}

func testZoneApps(t *testing.T, cluster *terrak8s.KubectlOptions, z testZones) {
	aApps := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, z.AApps())
	bApps := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, z.BApps())

	deployAndVerifyApp(t, cluster, aApps, writeTempYAML(t, renderTemplate(t, "./templates/a_test_application.yaml", z)), AAppsApplicationName)
	deployAndVerifyApp(t, cluster, bApps, writeTempYAML(t, renderTemplate(t, "./templates/b_test_application.yaml", z)), BAppsApplicationName)

	verifySourceReposAllowList(t, cluster, z)
	verifyAppsRunning(t, cluster, z)
	verifyNetworkPolicies(t, cluster, z)
}

func testPodsRunning(t *testing.T, nsOpts *terrak8s.KubectlOptions, podName string) {
	t.Helper()
	// 30 attempts, like the other waits in this suite. The Pod still has to be created by its own
	// child Application, pull the app and istio-proxy images onto a node that may have just joined,
	// and get its sidecar through the startup probe.
	_, err := retry.DoWithRetryE(t, fmt.Sprintf("pod %s/%s Running", nsOpts.Namespace, podName), 30, 10*time.Second,
		func() (string, error) {
			phase, err := terrak8s.RunKubectlAndGetOutputE(t, nsOpts, "get", "pod", podName, "-o", "jsonpath={.status.phase}")
			if err != nil {
				return "", err
			}
			if phase != "Running" {
				return "", fmt.Errorf("phase=%q", phase)
			}
			return phase, nil
		})
	if err != nil {
		// the Pod and its events say why it is not running, which the phase alone does not
		describe, _ := terrak8s.RunKubectlAndGetOutputE(t, nsOpts, "describe", "pod", podName)
		t.Logf("pod %s/%s:\n%s", nsOpts.Namespace, podName, describe)
	}
	require.NoError(t, err, "pod %s/%s never reached Running", nsOpts.Namespace, podName)
}

func deployAndVerifyApp(t *testing.T, cluster, appOpts *terrak8s.KubectlOptions, templatePath, appName string) {
	t.Helper()
	applyFile(t, cluster, templatePath)
	syncWithRetry(t, appOpts, appName)
	waitApplicationHealthy(t, appOpts, appName)
}

// verifySourceReposAllowList checks the environment-wide AppProject sourceRepos allow-list
// (global.sourceRepos, set to ghcr.io/entigolabs for these tests). The allowed-repo case is
// already covered above: every test app (repoURL ghcr.io/entigolabs) only syncs because that
// repo is in the list. Here we assert the negative: an Application pointing at a repo outside
// the list is rejected by ArgoCD and never deploys. Without a list the project allows any repo,
// and there is nothing to reject.
func verifySourceReposAllowList(t *testing.T, cluster *terrak8s.KubectlOptions, z testZones) {
	t.Run("sourcerepos-allow-list", func(t *testing.T) {
		repos, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "get", "appprojects.argoproj.io", "-A", "-o",
			fmt.Sprintf(`jsonpath={.items[?(@.metadata.name=="%s")].spec.sourceRepos}`, z.B()))
		require.NoError(t, err, "read the sourceRepos of AppProject %s", z.B())
		if repos == "" || strings.Contains(repos, `"*"`) {
			t.Skipf("AppProject %s allows any repo (sourceRepos=%s), global.sourceRepos is not set", z.B(), repos)
		}
		bApps := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, z.BApps())
		applyFile(t, cluster, writeTempYAML(t, renderTemplate(t, "./templates/b_denied_application.yaml", z)))
		defer func() {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, bApps, "delete", "application", BDeniedApplicationName, "--ignore-not-found")
		}()
		_, err = retry.DoWithRetryE(t, fmt.Sprintf("Application %q rejected by project", BDeniedApplicationName),
			healthRetries, healthInterval, func() (string, error) {
				msg, err := getAppField(t, bApps, BDeniedApplicationName, ".status.conditions[*].message")
				if err != nil {
					return "", err
				}
				if !strings.Contains(msg, "is not permitted in project") {
					return "", fmt.Errorf("conditions=%q", msg)
				}
				return msg, nil
			})
		require.NoError(t, err, "Application %q using a repo outside the allow-list was not rejected", BDeniedApplicationName)
	})
}

func verifyAppsRunning(t *testing.T, cluster *terrak8s.KubectlOptions, z testZones) {
	t.Run("apps-running", func(t *testing.T) {
		t.Run("a1", func(t *testing.T) {
			t.Parallel()
			nsOpts := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, "a1")
			testPodsRunning(t, nsOpts, "a1-curl")
			testPodNodeSelector(t, nsOpts, "a1-curl", "tenancy.entigo.com/zone", z.A())
		})
		t.Run("b1", func(t *testing.T) {
			t.Parallel()
			nsOpts := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, "b1")
			testPodsRunning(t, nsOpts, "b1-curl")
			testPodNodeSelector(t, nsOpts, "b1-curl", "tenancy.entigo.com/zone-pool", z.PoolB())
		})
	})
}

func testPodNodeSelector(t *testing.T, nsOpts *terrak8s.KubectlOptions, podName, key, value string) {
	t.Helper()
	pod, err := terrak8s.GetPodE(t, nsOpts, podName)
	require.NoError(t, err, "Failed to get pod %s/%s", nsOpts.Namespace, podName)
	require.Equal(t, value, pod.Spec.NodeSelector[key],
		"pod %s/%s nodeSelector[%q] mismatch (full: %v)", nsOpts.Namespace, podName, key, pod.Spec.NodeSelector)
}

func verifyNetworkPolicies(t *testing.T, cluster *terrak8s.KubectlOptions, z testZones) {
	// An OCI gateway runs in the cluster, so a route's policy admits its Pods by selector
	routeBySelector := z.Cloud() == cloudOracle
	t.Run("network-policies", func(t *testing.T) {
		t.Run("a1", func(t *testing.T) {
			t.Parallel()
			testNetworkPolicyMatchLabels(t, cluster, "a1", map[string]string{"tenancy.entigo.com/zone": z.A()})
		})
		t.Run("b1", func(t *testing.T) {
			t.Parallel()
			testNetworkPolicyMatchLabels(t, cluster, "b1", map[string]string{"kubernetes.io/metadata.name": "b1"})
		})
		t.Run("a1-target", func(t *testing.T) {
			t.Parallel()
			testTargetNetworkPolicy(t, cluster, "a1", "a1-a1-8080", "a1", "8080", false)
			testTargetNetworkPolicy(t, cluster, "a1", "a1-a1second-http", "a1second", "http", false)
		})
		t.Run("b1-target", func(t *testing.T) {
			t.Parallel()
			testTargetNetworkPolicy(t, cluster, "b1", "b1-b1-8080", "b1", "8080", false)
			testTargetNetworkPolicy(t, cluster, "b1", "b1-b1second-http", "b1second", "http", false)
		})
		t.Run("a1-route-target", func(t *testing.T) {
			t.Parallel()
			testTargetNetworkPolicy(t, cluster, "a1", "a1-route-a1-8080", "a1", "8080", routeBySelector)
			testTargetNetworkPolicy(t, cluster, "a1", "a1-route-a1second-http", "a1second", "http", routeBySelector)
		})
		t.Run("b1-route-target", func(t *testing.T) {
			t.Parallel()
			testTargetNetworkPolicy(t, cluster, "b1", "b1-route-b1-8080", "b1", "8080", routeBySelector)
			testTargetNetworkPolicy(t, cluster, "b1", "b1-route-b1second-http", "b1second", "http", routeBySelector)
		})
	})
}

func testNetworkPolicyMatchLabels(t *testing.T, cluster *terrak8s.KubectlOptions, namespace string, expectedLabels map[string]string) {
	t.Helper()
	nsOpts := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, namespace)
	name := fmt.Sprintf("%s-zone", namespace)

	policy, err := terrak8s.GetNetworkPolicyE(t, nsOpts, name)
	require.NoError(t, err, "Failed to get network policy")

	require.NotEmpty(t, policy.Spec.Ingress, "Ingress rules should not be empty")
	require.NotEmpty(t, policy.Spec.Ingress[0].From, "From peers should not be empty")
	require.NotNil(t, policy.Spec.Ingress[0].From[0].NamespaceSelector, "NamespaceSelector should not be nil")

	actualLabels := policy.Spec.Ingress[0].From[0].NamespaceSelector.MatchLabels
	require.Equal(t, expectedLabels, actualLabels, "NetworkPolicy matchLabels do not match expected values")
}

// testTargetNetworkPolicy verifies the NetworkPolicy generated for an Ingress path or an HTTPRoute
// backend, named <ingress|httpRoute>-<service>-<targetPort>. Its source peers come from the load
// balancer subnets (IngressClass -> IngressClassParams -> Subnet, or Gateway ->
// LoadBalancerConfiguration or ApplicationLoadBalancer -> Subnet), which differ per environment, so only
// the shape of the peers is asserted here. A gateway that runs in the cluster is admitted by
// selectors instead, which bySelector expects.
func testTargetNetworkPolicy(t *testing.T, cluster *terrak8s.KubectlOptions, namespace, name, expectedApp, expectedPort string, bySelector bool) {
	t.Helper()
	nsOpts := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, namespace)
	// Generated only after the tenancy function observes the Ingress and Service
	waitResourceExists(t, nsOpts, "networkpolicy", name, healthRetries, healthInterval)

	policy, err := terrak8s.GetNetworkPolicyE(t, nsOpts, name)
	require.NoError(t, err, "Failed to get target network policy %s/%s", namespace, name)

	require.Equal(t, map[string]string{"app": expectedApp}, policy.Spec.PodSelector.MatchLabels,
		"podSelector mismatch for %s/%s", namespace, name)
	require.Len(t, policy.Spec.Ingress, 1, "expected a single ingress rule in %s/%s", namespace, name)
	require.Len(t, policy.Spec.Ingress[0].Ports, 1, "expected a single port in %s/%s", namespace, name)
	require.NotNil(t, policy.Spec.Ingress[0].Ports[0].Port)
	require.Equal(t, expectedPort, policy.Spec.Ingress[0].Ports[0].Port.String(),
		"port mismatch for %s/%s", namespace, name)
	require.NotNil(t, policy.Spec.Ingress[0].Ports[0].Protocol)
	require.Equal(t, "TCP", string(*policy.Spec.Ingress[0].Ports[0].Protocol))

	// An empty From means allow from anywhere
	require.NotEmpty(t, policy.Spec.Ingress[0].From, "%s/%s must restrict sources to the load balancer subnets", namespace, name)
	for _, peer := range policy.Spec.Ingress[0].From {
		if bySelector {
			require.Nil(t, peer.IPBlock, "%s/%s peers must not be ipBlocks", namespace, name)
			require.NotNil(t, peer.NamespaceSelector, "%s/%s peers must select the gateway's namespace", namespace, name)
			require.NotNil(t, peer.PodSelector, "%s/%s peers must select the gateway's pods", namespace, name)
			continue
		}
		require.NotNil(t, peer.IPBlock, "%s/%s peers must be ipBlocks", namespace, name)
		_, _, err := net.ParseCIDR(peer.IPBlock.CIDR)
		require.NoError(t, err, "invalid CIDR %q in %s/%s", peer.IPBlock.CIDR, namespace, name)
		require.Nil(t, peer.NamespaceSelector, "%s/%s peers must not select namespaces", namespace, name)
		require.Nil(t, peer.PodSelector, "%s/%s peers must not select pods", namespace, name)
	}
}
