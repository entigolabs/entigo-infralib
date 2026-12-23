package test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/entigolabs/entigo-infralib-test/env"
	"github.com/entigolabs/entigo-infralib-test/k8s"
	terrak8s "github.com/gruntwork-io/terratest/modules/k8s"
	"github.com/gruntwork-io/terratest/modules/retry"
	"github.com/stretchr/testify/require"
)

// testPlatformApisAzure runs the Azure Zone test on an environment's cluster.
func testPlatformApisAzure(t *testing.T, e *env.Environment) {
	c := k8s.Connect(t, e)
	cluster, _ := setupKubectlClients(c.Context, e.Prefix)
	if !loadSuiteConfig().Has("zone") {
		t.Skip("the zone suite is not among the affected suites")
	}
	testAzureZone(t, cluster)
}

// testAzureZone creates a Zone with two AKS node pools and a namespace pinned to one of them, checks
// that a Pod in the namespace runs on a node of that pool and is reached through each gateway, and
// replaces the nodes of both pools.
func testAzureZone(t *testing.T, cluster *terrak8s.KubectlOptions) {
	t.Run("packages", func(t *testing.T) {
		checkPlatformApisHaveRequiredPackages(t, cluster, ZoneConfigurationName, TenancyFunctionName)
	})
	if t.Failed() {
		return
	}

	t.Run("zone", func(t *testing.T) {
		applyTemplate(t, cluster, AzureZoneTemplate,
			rolloutZoneData{Name: AzureZoneName, InstanceType: azureZoneVMSize(t, cluster), Pools: AzureZonePools})
		waitSyncedAndReady(t, cluster, ZoneKind, AzureZoneName, 60, 10*time.Second)
		waitSyncedAndReadyByLabel(t, azureProviderOptions(cluster), AzureNodePoolKind, AzureZoneName, 60, 10*time.Second)
		waitZoneNodesReady(t, cluster, AzureZoneName)
	})
	if t.Failed() {
		return
	}

	t.Run("pod-on-pool", func(t *testing.T) {
		applyFile(t, cluster, "./templates/azure_zone_namespace.yaml")
		waitNamespacePoliciesReady(t, cluster, AzureZoneName, AzureZoneNamespace)
		if t.Failed() {
			return
		}
		applyFile(t, cluster, "./templates/azure_zone_pod.yaml")
		nsOpts := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, AzureZoneNamespace)
		zonePool := AzureZoneName + "-" + AzureZonePool

		testPodsRunning(t, nsOpts, AzureZonePodName)
		testPodNodeSelector(t, nsOpts, AzureZonePodName, zonePoolKey, zonePool)

		pod, err := terrak8s.GetPodE(t, nsOpts, AzureZonePodName)
		require.NoError(t, err)
		nodePool, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "get", "node", pod.Spec.NodeName,
			"-o", `jsonpath={.metadata.labels.tenancy\.entigo\.com/zone-pool}`)
		require.NoError(t, err)
		require.Equal(t, zonePool, nodePool, "pod %s/%s runs on node %s outside pool %s",
			AzureZoneNamespace, AzureZonePodName, pod.Spec.NodeName, zonePool)
	})
	if t.Failed() {
		return
	}

	t.Run("gateways", func(t *testing.T) {
		testAzureZoneGateways(t, cluster)
	})
	if t.Failed() {
		return
	}

	t.Run("rollout", func(t *testing.T) {
		testAzureZoneRollout(t, context.Background(), cluster)
	})
}

// testAzureZoneGateways checks that the Zone lets the AGC behind each gateway reach an app in its
// namespace. The namespace's own NetworkPolicy admits only the Zone's Pods, so the AGC gets in only
// through the policy the Zone generates for its route.
func testAzureZoneGateways(t *testing.T, cluster *terrak8s.KubectlOptions) {
	applyFile(t, cluster, AzureZoneAppTemplate)
	nsOpts := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, AzureZoneNamespace)
	testPodsRunning(t, nsOpts, AzureZoneEchoPodName)
	testPodsRunning(t, nsOpts, AzureZoneClientPodName)
	if t.Failed() {
		return
	}
	routes := map[string]string{
		"external": "azure1.biz-net-dns.azure.infralib.entigo.io",
		"internal": "azure1.biz-net-dns-int.azure.infralib.entigo.io",
	}
	for gateway, host := range routes {
		t.Run(gateway, func(t *testing.T) {
			t.Parallel()
			route := "echo-" + gateway
			testTargetNetworkPolicy(t, cluster, AzureZoneNamespace, route+"-echo-8080", "echo", "8080", false)
			gatewayOpts := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, AzureGatewayNamespace)
			address, err := terrak8s.RunKubectlAndGetOutputE(t, gatewayOpts, "get", "gateway", gateway,
				"-o", "jsonpath={.status.addresses[0].value}")
			require.NoError(t, err)
			require.NotEmpty(t, address, "gateway %s/%s has no address", AzureGatewayNamespace, gateway)
			// the AGC takes a while to program a new route
			_, err = retry.DoWithRetryE(t, fmt.Sprintf("%s reached through gateway %s", AzureZoneEchoPodName, gateway),
				healthRetries, healthInterval, func() (string, error) {
					code, err := terrak8s.RunKubectlAndGetOutputE(t, nsOpts, "exec", AzureZoneClientPodName, "--",
						"curl", "-sk", "-m", "10", "-o", "/dev/null", "-w", "%{http_code}",
						"--connect-to", host+":443:"+address+":443", "https://"+host+"/clientip")
					if err != nil {
						return "", err
					}
					if code != "200" {
						return "", fmt.Errorf("HTTP %s", code)
					}
					return code, nil
				})
			require.NoError(t, err)
		})
	}
}

// azureProviderOptions reads the node pools, which are in the provider's namespace.
func azureProviderOptions(cluster *terrak8s.KubectlOptions) *terrak8s.KubectlOptions {
	return terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, AzureProviderNamespace)
}

// azureZoneVMSize returns the VM size the Azure Zone runs with, so that applying it doesn't undo the
// change of an earlier rollout test.
func azureZoneVMSize(t *testing.T, cluster *terrak8s.KubectlOptions) string {
	t.Helper()
	out, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "get", ZoneKind, AzureZoneName, "--ignore-not-found", "-o",
		fmt.Sprintf(`jsonpath={.spec.pools[?(@.name=="%s")].requirements[?(@.key=="instance-type")].values[0]}`, AzureZonePool))
	require.NoError(t, err, "read the VM size of zone %s", AzureZoneName)
	if strings.TrimSpace(out) == AzureZoneRolloutVMSize {
		return AzureZoneRolloutVMSize
	}
	return AzureZoneVMSize
}

// testAzureZoneRollout switches the VM size of every pool of the Azure Zone, for which AKS moves each
// pool's nodes through a temporary pool. The new nodes are told apart by their VM size, as AKS can
// give them the names of the old ones.
func testAzureZoneRollout(t *testing.T, ctx context.Context, cluster *terrak8s.KubectlOptions) {
	zonePools := zonePoolNames(AzureZoneName, AzureZonePools)
	provider := azureProviderOptions(cluster)
	waitRolloutSettled(t, ctx, provider, azureRolloutTarget, AzureZoneName, zonePools)
	data := rolloutZoneData{Name: AzureZoneName, InstanceType: AzureZoneRolloutVMSize, Pools: AzureZonePools}
	if azureZoneVMSize(t, cluster) == AzureZoneRolloutVMSize {
		data.InstanceType = AzureZoneVMSize
	}
	applyTemplate(t, cluster, AzureZoneTemplate, data)
	watchRollout(t, ctx, provider, azureRolloutTarget, AzureZoneName, zonePools, func(state rolloutState) error {
		if err := settledError(state, azureRolloutTarget, zonePools); err != nil {
			return err
		}
		for _, zonePool := range zonePools {
			for _, node := range state.nodes[zonePool] {
				if got := node.Metadata.Labels["node.kubernetes.io/instance-type"]; got != data.InstanceType {
					return fmt.Errorf("pool %s node %s is %s", zonePool, node.Metadata.Name, got)
				}
			}
		}
		return nil
	})
}
