package test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/entigolabs/entigo-infralib-test/env"
	"github.com/entigolabs/entigo-infralib-test/k8s"
	terrak8s "github.com/gruntwork-io/terratest/modules/k8s"
	"github.com/gruntwork-io/terratest/modules/retry"
	"github.com/stretchr/testify/require"
)

// TestPlatformApis runs the end-to-end suites on the environments the
// platform-apis module is part of (one parallel subtest each). The map must
// name exactly those environments. aws_biz runs every suite with zone access
// from roleMapping groups; aws_pri runs the zone suite with zone access from
// RoleGrants (authz.enabled), the other suites need what only aws_biz has.
// oracle_biz runs the OCI Zone test and azure_biz the Azure one.
func TestPlatformApis(t *testing.T) {
	env.RunEach(t, map[string]env.TestFunc{
		"aws_biz": func(t *testing.T, e *env.Environment) {
			testPlatformApis(t, e, nil, testZones{domain: "biz-net-route53.infralib.entigo.io",
				gateway: "service", gatewayNamespace: "aws-alb-biz", serviceIngressClass: "service", secretStoreWrite: true,
				rollout: true})
		},
		"aws_pri": func(t *testing.T, e *env.Environment) {
			testPlatformApis(t, e, []string{"zone"}, testZones{prefix: "pri-", domain: "pri-net-route53.infralib.entigo.io",
				gateway: "internal", gatewayNamespace: "aws-alb-pri", serviceIngressClass: "internal"})
		},
		"oracle_biz": func(t *testing.T, e *env.Environment) {
			t.Run("oci", func(t *testing.T) { testPlatformApisOCI(t, e) })
			// internal is the only ingress class and gateway
			t.Run("shared", func(t *testing.T) {
				testPlatformApis(t, e, []string{"zone"}, testZones{cloud: cloudOracle,
					domain: "biz-net-dns-int.oci.infralib.entigo.io", gateway: "internal",
					gatewayNamespace: "oracle-gateway-biz", serviceIngressClass: "internal",
					ingressClass: "internal", externalIngressClass: "internal",
					imageRegistry: "docker.io", ingressAnnotations: map[string]string{}})
			})
		},
		"oracle_pri": func(t *testing.T, e *env.Environment) { t.Skip("the OCI Zone test runs on oracle_biz only") },
		"azure_biz": func(t *testing.T, e *env.Environment) {
			t.Run("azure", func(t *testing.T) { testPlatformApisAzure(t, e) })
			// azure-alb-external is the only ingress class, its Ingresses name the gateway's load balancer
			t.Run("shared", func(t *testing.T) {
				testPlatformApis(t, e, []string{"zone"}, testZones{cloud: cloudAzure,
					domain: "biz-net-dns.azure.infralib.entigo.io", gateway: "external",
					gatewayNamespace: AzureGatewayNamespace, serviceIngressClass: "azure-alb-external",
					ingressClass: "azure-alb-external", externalIngressClass: "azure-alb-external",
					imageRegistry: "docker.io", ingressAnnotations: map[string]string{
						"alb.networking.azure.io/alb-name":      AzureGatewayNamespace,
						"alb.networking.azure.io/alb-namespace": AzureGatewayNamespace,
					}})
			})
		},
		"azure_pri": func(t *testing.T, e *env.Environment) { t.Skip("the Azure Zone test runs on azure_biz only") },
	})
}

func testPlatformApis(t *testing.T, e *env.Environment, only []string, z testZones) {
	// The framework picks the kubeconfig context of the environment's cluster
	// and checks it answers; the suites then drive kubectl through terratest.
	c := k8s.Connect(t, e)
	cfg := loadSuiteConfig().Only(only)

	cluster, argocd := setupKubectlClients(c.Context, e.Prefix)

	waitPackagesReady(t, cfg, cluster)
	if t.Failed() {
		return
	}

	t.Run("setup-zone", func(t *testing.T) {
		setupZoneSync(t, cfg, cluster, argocd, z)
	})
	if t.Failed() {
		t.Fatal("Zones deployment failed. Can not run tests.")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	t.Run("parallel-tests", func(t *testing.T) {
		startSuite := func(name string, cancelOnFail bool, fn func(*testing.T, context.Context)) {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				defer func() {
					if cancelOnFail && t.Failed() {
						cancel()
					}
				}()
				fn(t, ctx)
			})
		}
		runSuite := func(name string, fn func(*testing.T, context.Context)) { startSuite(name, true, fn) }

		if cfg.Has("zone") {
			runSuite("zone", func(t *testing.T, ctx context.Context) { testZone(t, ctx, cluster, argocd, z) })
		}
		if cfg.Has("zone") && z.rollout {
			// A failed rollout doesn't skip the other suites, as it fails late into the run.
			startSuite("zone-rollout", false, func(t *testing.T, ctx context.Context) { testZoneRollout(t, ctx, cluster) })
		}
		if cfg.Has("postgresql") {
			runSuite("postgresql", func(t *testing.T, ctx context.Context) { testPostgresql(t, ctx, cluster, argocd) })
		}
		if cfg.Has("valkey") {
			runSuite("valkey", func(t *testing.T, ctx context.Context) { testValkey(t, ctx, cluster, argocd) })
		}
		if cfg.Has("rabbitmq") {
			runSuite("rabbitmq", func(t *testing.T, ctx context.Context) { testRabbitMQ(t, ctx, cluster, argocd) })
		}
		if cfg.Has("mariadb") {
			runSuite("mariadb", func(t *testing.T, ctx context.Context) { testMariadb(t, ctx, cluster, argocd) })
		}
		if cfg.Has("s3bucket") {
			runSuite("s3bucket", func(t *testing.T, ctx context.Context) { testS3Bucket(t, ctx, cluster, argocd) })
		}
		if cfg.Has("cronjob") {
			runSuite("cronjob", func(t *testing.T, ctx context.Context) { testCronjob(t, ctx, cluster, argocd) })
		}
		if cfg.Has("kafka") {
			runSuite("kafka", func(t *testing.T, ctx context.Context) { testKafka(t, ctx, cluster, argocd) })
		}
		if cfg.Has("repository") {
			runSuite("repository", func(t *testing.T, ctx context.Context) { testRepository(t, ctx, cluster, argocd) })
		}
		if cfg.Has("webapp") {
			runSuite("webapp", func(t *testing.T, ctx context.Context) { testWebApp(t, ctx, cluster, argocd) })
		}
		if cfg.Has("webaccess") {
			runSuite("webaccess", func(t *testing.T, ctx context.Context) { testWebAccess(t, ctx, cluster, argocd) })
		}
	})
}

func waitPackagesReady(t *testing.T, cfg SuiteConfig, cluster *terrak8s.KubectlOptions) {
	t.Helper()
	t.Run("packages", func(t *testing.T) {
		if cfg.Has("cronjob") {
			t.Run("cronjob", func(t *testing.T) {
				t.Parallel()
				checkPlatformApisHaveRequiredPackages(t, cluster, CronjobConfigurationName, WorkloadFunctionName)
			})
		}
		if cfg.Has("kafka") {
			t.Run("kafka", func(t *testing.T) {
				t.Parallel()
				checkPlatformApisHaveRequiredPackages(t, cluster, KafkaConfigurationName, QueueFunctionName)
			})
		}
		if cfg.Has("postgresql") {
			t.Run("postgresql", func(t *testing.T) {
				t.Parallel()
				checkPlatformApisHaveRequiredPackages(t, cluster, PostgresqlConfigurationName, DatabaseFunctionName)
			})
		}
		if cfg.Has("repository") {
			t.Run("repository", func(t *testing.T) {
				t.Parallel()
				checkPlatformApisHaveRequiredPackages(t, cluster, RepositoryConfigurationName, ArtifactFunctionName)
			})
		}
		if cfg.Has("s3bucket") {
			t.Run("s3bucket", func(t *testing.T) {
				t.Parallel()
				checkPlatformApisHaveRequiredPackages(t, cluster, S3BucketConfigurationName, StorageFunctionName)
			})
		}
		if cfg.Has("valkey") {
			t.Run("valkey", func(t *testing.T) {
				t.Parallel()
				checkPlatformApisHaveRequiredPackages(t, cluster, ValkeyConfigurationName, DatabaseFunctionName)
			})
		}
		if cfg.Has("rabbitmq") {
			t.Run("rabbitmq", func(t *testing.T) {
				t.Parallel()
				checkPlatformApisHaveRequiredPackages(t, cluster, RabbitMQConfigurationName, MqFunctionName)
			})
		}
		if cfg.Has("mariadb") {
			t.Run("mariadb", func(t *testing.T) {
				t.Parallel()
				checkPlatformApisHaveRequiredPackages(t, cluster, MariadbConfigurationName, DatabaseFunctionName)
			})
		}
		if cfg.Has("webaccess") {
			t.Run("webaccess", func(t *testing.T) {
				t.Parallel()
				checkPlatformApisHaveRequiredPackages(t, cluster, WebaccessConfigurationName, NetwokringFunctionName)
			})
		}
		if cfg.Has("webapp") {
			t.Run("webapp", func(t *testing.T) {
				t.Parallel()
				checkPlatformApisHaveRequiredPackages(t, cluster, WebappConfigurationName, WorkloadFunctionName)
			})
		}
		if cfg.Has("zone") {
			t.Run("zone", func(t *testing.T) {
				t.Parallel()
				checkPlatformApisHaveRequiredPackages(t, cluster, ZoneConfigurationName, TenancyFunctionName)
			})
		}
	})
}

func checkPlatformApisHaveRequiredPackages(t *testing.T, cluster *terrak8s.KubectlOptions, configurationName, functionName string) {
	t.Run("configuration", func(t *testing.T) {
		t.Parallel()
		waitCrossplanePackageReady(t, cluster, ConfigurationKind, configurationName)
	})
	t.Run("function", func(t *testing.T) {
		t.Parallel()
		waitCrossplanePackageReady(t, cluster, FunctionKind, functionName)
	})
}

// setupKubectlClients returns kubectl options for the cluster (no namespace)
// and for its ArgoCD, which the environments install as argocd-<prefix>. The
// kubeconfig is the executor's, where KUBECONFIG points (the test container
// mounts it there); an empty path lets terratest use the default location.
func setupKubectlClients(contextName, prefix string) (*terrak8s.KubectlOptions, *terrak8s.KubectlOptions) {
	argocdNamespace := fmt.Sprintf("argocd-%s", prefix)
	kubeconfig := os.Getenv("KUBECONFIG")
	cluster := terrak8s.NewKubectlOptions(contextName, kubeconfig, "")
	argocd := terrak8s.NewKubectlOptions(contextName, kubeconfig, argocdNamespace)
	return cluster, argocd
}

func setupZoneSync(t *testing.T, cfg SuiteConfig, cluster, argocd *terrak8s.KubectlOptions, z testZones) {
	t.Helper()

	applyFile(t, cluster, writeTempYAML(t, renderTemplate(t, "./templates/zone_test_application.yaml",
		zoneApplicationData{Namespace: argocd.Namespace, Prefix: z.Prefix(), Cloud: string(z.Cloud())})))
	syncWithRetry(t, argocd, ZoneApplicationName)

	t.Run("zone-readiness", func(t *testing.T) {
		// On a freshly provisioned environment a Zone builds its IAM role chain, access entry and node
		// group one reconcile after another and takes a little over six minutes to become Ready; on a
		// warm environment it is seconds. Fifteen minutes keeps the first run of the day from failing here.
		t.Run("zone-a", func(t *testing.T) {
			t.Parallel()
			waitSyncedAndReady(t, cluster, ZoneKind, z.A(), 90, 10*time.Second)
			waitZoneNodegroupReady(t, cluster, z.Cloud(), z.A())
			waitZoneNodesReady(t, cluster, z.A())
			preCreateTestNamespaces(t, cfg, cluster)
		})
		t.Run("zone-b", func(t *testing.T) {
			t.Parallel()
			waitSyncedAndReady(t, cluster, ZoneKind, z.B(), 90, 10*time.Second)
			waitZoneNodegroupReady(t, cluster, z.Cloud(), z.B())
			waitZoneNodesReady(t, cluster, z.B())
		})
	})
	if t.Failed() {
		return
	}

	waitApplicationHealthy(t, argocd, ZoneApplicationName)
}

func preCreateTestNamespaces(t *testing.T, cfg SuiteConfig, cluster *terrak8s.KubectlOptions) {
	t.Helper()

	suites := []string{"cronjob", "postgresql", "repository", "s3bucket", "valkey", "mariadb", "rabbitmq", "webapp", "webaccess", "kafka"}

	t.Run("pre-create-namespaces", func(t *testing.T) {
		for _, suite := range suites {
			if !cfg.Has(suite) {
				continue
			}
			suite := suite
			t.Run(suite, func(t *testing.T) {
				t.Parallel()
				yaml := fmt.Sprintf(`apiVersion: v1
kind: Namespace
metadata:
  name: test-%s
  labels:
    tenancy.entigo.com/zone: a
    pod-security.kubernetes.io/enforce: baseline
    pod-security.kubernetes.io/warn: baseline
`, suite)
				f, err := os.CreateTemp("", "ns-"+suite+"-*.yaml")
				require.NoError(t, err)
				defer os.Remove(f.Name())
				_, err = f.WriteString(yaml)
				require.NoError(t, err)
				require.NoError(t, f.Close())
				applyFile(t, cluster, f.Name())
			})
		}
	})
}

// waitZoneNodegroupReady waits for the first node group or node pool of the zone to be Ready. On Azure
// they are in the provider's namespace.
func waitZoneNodegroupReady(t *testing.T, cluster *terrak8s.KubectlOptions, c cloud, zone string) {
	t.Helper()
	kind, opts := NodeGroupKind, cluster
	switch c {
	case cloudAzure:
		kind, opts = AzureNodePoolKind, azureProviderOptions(cluster)
	case cloudOracle:
		kind = OCINodePoolKind
	}
	_, err := retry.DoWithRetryE(t, fmt.Sprintf("zone %q NodeGroup Ready", zone), 30, 10*time.Second,
		func() (string, error) {
			status, err := terrak8s.RunKubectlAndGetOutputE(t, opts, "get", kind,
				"-l", fmt.Sprintf("crossplane.io/composite=%s", zone),
				"-o", `jsonpath={.items[0].status.conditions[?(@.type=="Ready")].status}`)
			if err != nil {
				return "", err
			}
			if status != "True" {
				return "", fmt.Errorf("zone %q NodeGroup not Ready: %q", zone, status)
			}
			return status, nil
		})
	require.NoError(t, err, "zone %q NodeGroup never became Ready", zone)
}

// waitZoneNodesReady waits until every Pool of the zone has a node that is Ready.
//
// A NodeGroup that reports Ready only means AWS finished creating it. The instances still have to
// join the cluster and pick up their tenancy labels before a Pod pinned to that Pool can be
// scheduled at all. On the first run of a day none of it exists yet: infralib's stable and release
// cycles do not run this module's tests, so a platform-apis PR is what creates the Zones and their
// NodeGroups from scratch. Waiting for capacity here keeps that provisioning time out of the
// per-Pod waits, which would otherwise have to absorb it and time out instead.
//
// Every Pool is checked, not just the first one. Zone "b" has two, and its test Namespace pins
// Pods to one of them, so a Ready node in the other Pool does not help it.
func waitZoneNodesReady(t *testing.T, cluster *terrak8s.KubectlOptions, zone string) {
	t.Helper()

	pools, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "get", ZoneKind, zone,
		"-o", "jsonpath={.spec.pools[*].name}")
	require.NoError(t, err, "could not read the Pools of zone %q", zone)
	require.NotEmpty(t, pools, "zone %q has no Pools", zone)

	for _, pool := range strings.Fields(pools) {
		zonePool := fmt.Sprintf("%s-%s", zone, pool)
		_, err := retry.DoWithRetryE(t, fmt.Sprintf("zone %q pool %q Ready node", zone, pool),
			30, 10*time.Second, func() (string, error) {
				statuses, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "get", "nodes",
					"-l", "tenancy.entigo.com/zone-pool="+zonePool,
					"-o", `jsonpath={range .items[*]}{.status.conditions[?(@.type=="Ready")].status}{"\n"}{end}`)
				if err != nil {
					return "", err
				}
				for _, status := range strings.Fields(statuses) {
					if status == "True" {
						return zonePool, nil
					}
				}
				return "", fmt.Errorf("no Ready node carries tenancy.entigo.com/zone-pool=%s yet", zonePool)
			})
		require.NoError(t, err, "zone %q pool %q never got a Ready node", zone, pool)
	}
}
