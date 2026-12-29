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

// not in TestPlatformApis yet: RunEach refuses a test for an environment that does not list the module
func testPlatformApisGoogle(t *testing.T, e *env.Environment) {
	c := k8s.Connect(t, e)
	cluster, _ := setupKubectlClients(c.Context, e.Prefix)
	if !loadSuiteConfig().Has("zone") {
		t.Skip("the zone suite is not among the affected suites")
	}
	testGoogleZone(t, cluster)
}

func testGoogleZone(t *testing.T, cluster *terrak8s.KubectlOptions) {
	t.Run("packages", func(t *testing.T) {
		checkPlatformApisHaveRequiredPackages(t, cluster, ZoneConfigurationName, TenancyFunctionName)
	})
	if t.Failed() {
		return
	}

	t.Run("zone", func(t *testing.T) {
		applyTemplate(t, cluster, GoogleZoneTemplate,
			rolloutZoneData{Name: GoogleZoneName, InstanceType: googleZoneMachineType(t, cluster), Pools: GoogleZonePools})
		waitSyncedAndReady(t, cluster, ZoneKind, GoogleZoneName, 60, 10*time.Second)
		waitSyncedAndReadyByLabel(t, googleProviderOptions(cluster), GoogleNodePoolKind, GoogleZoneName, 60, 10*time.Second)
		waitZoneNodesReady(t, cluster, GoogleZoneName)
	})
	if t.Failed() {
		return
	}

	t.Run("node-pools", func(t *testing.T) {
		testGoogleZoneNodePools(t, cluster)
	})
	if t.Failed() {
		return
	}

	t.Run("pod-on-pool", func(t *testing.T) {
		applyFile(t, cluster, "./templates/google_zone_namespace.yaml")
		waitNamespacePoliciesReady(t, cluster, GoogleZoneName, GoogleZoneNamespace)
		if t.Failed() {
			return
		}
		applyFile(t, cluster, "./templates/google_zone_pod.yaml")
		nsOpts := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, GoogleZoneNamespace)
		zonePool := GoogleZoneName + "-" + GoogleZonePool

		testPodsRunning(t, nsOpts, GoogleZonePodName)
		testPodNodeSelector(t, nsOpts, GoogleZonePodName, zonePoolKey, zonePool)

		pod, err := terrak8s.GetPodE(t, nsOpts, GoogleZonePodName)
		require.NoError(t, err)
		nodePool, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "get", "node", pod.Spec.NodeName,
			"-o", `jsonpath={.metadata.labels.tenancy\.entigo\.com/zone-pool}`)
		require.NoError(t, err)
		require.Equal(t, zonePool, nodePool, "pod %s/%s runs on node %s outside pool %s",
			GoogleZoneNamespace, GoogleZonePodName, pod.Spec.NodeName, zonePool)
	})
	if t.Failed() {
		return
	}

	t.Run("gateways", func(t *testing.T) {
		testGoogleZoneGateways(t, cluster)
	})
	if t.Failed() {
		return
	}

	t.Run("rollout", func(t *testing.T) {
		testGoogleZoneRollout(t, context.Background(), cluster)
	})
}

func testGoogleZoneNodePools(t *testing.T, cluster *terrak8s.KubectlOptions) {
	provider := googleProviderOptions(cluster)
	zonePools := zonePoolNames(GoogleZoneName, GoogleZonePools)
	waitRolloutSettled(t, context.Background(), provider, googleRolloutTarget, GoogleZoneName, zonePools)
	for _, zonePool := range zonePools {
		externalName := getField(t, provider, GoogleNodePoolKind, zonePool, `.metadata.annotations.crossplane\.io/external-name`)
		require.Regexp(t, "^"+zonePool+"-[0-9a-f]{8}$", externalName, "GKE name of node pool %s", zonePool)
		nodes, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "get", "nodes",
			"-l", "cloud.google.com/gke-nodepool="+externalName+","+zonePoolKey+"="+zonePool,
			"-o", "jsonpath={.items[*].metadata.name}")
		require.NoError(t, err)
		require.NotEmpty(t, nodes, "GKE node pool %s has no node labelled %s=%s", externalName, zonePoolKey, zonePool)
	}

	waitFieldEquals(t, provider, GoogleNodePoolKind, GoogleZoneName+"-"+GoogleZonePools[1], ".spec.forProvider.version", "",
		healthRetries, healthInterval)
}

func testGoogleZoneGateways(t *testing.T, cluster *terrak8s.KubectlOptions) {
	applyFile(t, cluster, GoogleZoneAppTemplate)
	nsOpts := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, GoogleZoneNamespace)
	testPodsRunning(t, nsOpts, GoogleZoneEchoPodName)
	testPodsRunning(t, nsOpts, GoogleZoneClientPodName)
	if t.Failed() {
		return
	}
	routes := map[string]string{
		"external": "google1.biz-net-dns.gcp.infralib.entigo.io",
		"internal": "google1.biz-net-dns-int.gcp.infralib.entigo.io",
	}
	for gateway, host := range routes {
		t.Run(gateway, func(t *testing.T) {
			t.Parallel()
			route := "echo-" + gateway
			testTargetNetworkPolicy(t, cluster, GoogleZoneNamespace, route+"-echo-8080", "echo", "8080", false)
			gatewayOpts := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, GoogleGatewayNamespace)
			address, err := terrak8s.RunKubectlAndGetOutputE(t, gatewayOpts, "get", "gateway", GoogleGatewayNamespace+"-"+gateway,
				"-o", "jsonpath={.status.addresses[0].value}")
			require.NoError(t, err)
			require.NotEmpty(t, address, "gateway %s/%s-%s has no address", GoogleGatewayNamespace, GoogleGatewayNamespace, gateway)
			// a load balancer takes longer than healthRetries to serve a new route
			_, err = retry.DoWithRetryE(t, fmt.Sprintf("%s reached through gateway %s", GoogleZoneEchoPodName, gateway),
				3*healthRetries, healthInterval, func() (string, error) {
					code, err := terrak8s.RunKubectlAndGetOutputE(t, nsOpts, "exec", GoogleZoneClientPodName, "--",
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

func googleProviderOptions(cluster *terrak8s.KubectlOptions) *terrak8s.KubectlOptions {
	return terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, GoogleProviderNamespace)
}

func googleZoneMachineType(t *testing.T, cluster *terrak8s.KubectlOptions) string {
	t.Helper()
	out, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "get", ZoneKind, GoogleZoneName, "--ignore-not-found", "-o",
		fmt.Sprintf(`jsonpath={.spec.pools[?(@.name=="%s")].requirements[?(@.key=="instance-type")].values[0]}`, GoogleZonePool))
	require.NoError(t, err, "read the machine type of zone %s", GoogleZoneName)
	if strings.TrimSpace(out) == GoogleZoneRolloutMachineType {
		return GoogleZoneRolloutMachineType
	}
	return GoogleZoneMachineType
}

func testGoogleZoneRollout(t *testing.T, ctx context.Context, cluster *terrak8s.KubectlOptions) {
	zonePools := zonePoolNames(GoogleZoneName, GoogleZonePools)
	provider := googleProviderOptions(cluster)
	waitRolloutSettled(t, ctx, provider, googleRolloutTarget, GoogleZoneName, zonePools)
	data := rolloutZoneData{Name: GoogleZoneName, InstanceType: GoogleZoneRolloutMachineType, Pools: GoogleZonePools}
	if googleZoneMachineType(t, cluster) == GoogleZoneRolloutMachineType {
		data.InstanceType = GoogleZoneMachineType
	}
	applyTemplate(t, cluster, GoogleZoneTemplate, data)
	watchRollout(t, ctx, provider, googleRolloutTarget, GoogleZoneName, zonePools, func(state rolloutState) error {
		if err := settledError(state, googleRolloutTarget, zonePools); err != nil {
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
