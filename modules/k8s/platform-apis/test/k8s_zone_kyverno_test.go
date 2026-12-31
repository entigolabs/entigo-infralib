package test

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	terrak8s "github.com/gruntwork-io/terratest/modules/k8s"
	"github.com/gruntwork-io/terratest/modules/retry"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// testZoneKyverno runs live Kyverno policy e2e tests that mirror the static policy tests in
// compositions/zone/test/zone_kyverno_policies_test.go, but exercise the real admission webhooks
// running in the cluster.
//
// Role-based tests: in group mode (ContributorDeny, MaintainerNamespaceDeny, MaintainerInfralibZoneDeny)
// they log in as the contributor and maintainer IAM users on EKS, skipped when their env vars are not
// set, and impersonate the contributor and maintainer groups elsewhere; in authz mode they impersonate
// the RoleGrant entries kept in kcp (testKyvernoAuthz).
func testZoneKyverno(t *testing.T, cluster *terrak8s.KubectlOptions, z testZones) {
	t.Run("zone-kyverno", func(t *testing.T) {
		ensureKyvernoTestNamespace(t, cluster, z)
		if t.Failed() {
			return
		}

		t.Run("NamespacePodSecurity", func(t *testing.T) {
			t.Parallel()
			testKyvernoNamespacePodSecurity(t, cluster, z)
		})
		t.Run("ZoneDeletionCheck", func(t *testing.T) {
			t.Parallel()
			testKyvernoZoneDeletionCheck(t, cluster, z)
		})
		t.Run("ZoneNamespaceOwnership", func(t *testing.T) {
			t.Parallel()
			testKyvernoZoneNamespaceOwnership(t, cluster, z)
		})
		t.Run("GenerateNamespaceFromArgoApp", func(t *testing.T) {
			t.Parallel()
			testKyvernoGenerateNamespaceFromArgoApp(t, cluster, z)
		})
		t.Run("ZoneNamespaceDeletionCheck", func(t *testing.T) {
			t.Parallel()
			testKyvernoZoneNamespaceDeletionCheckResources(t, cluster, z)
		})
		t.Run("AppsNamespaceRestriction", func(t *testing.T) {
			t.Parallel()
			testKyvernoAppsNamespaceRestriction(t, cluster, z)
		})
		t.Run("NamespaceArgoCDMetadata", func(t *testing.T) {
			t.Parallel()
			testKyvernoNamespaceArgoCDMetadata(t, cluster, z)
		})
		t.Run("PodNodeSelector", func(t *testing.T) {
			t.Parallel()
			testKyvernoPodNodeSelector(t, cluster, z)
		})
		if a := readZoneAuthz(t, cluster); a.Enabled {
			testKyvernoAuthz(t, cluster, a, z)
			return
		}
		contributor, maintainer := groupRoleKubectlOptions(t, cluster, z)
		if contributor != nil {
			waitNamespaceRoleBinding(t, cluster, KyvernoTestNSName, "contributor")
			t.Run("ContributorDeny", func(t *testing.T) {
				t.Parallel()
				testKyvernoContributorDeny(t, contributor, z)
			})
		}
		if maintainer != nil {
			waitNamespaceRoleBinding(t, cluster, KyvernoTestNSName, "maintainer")
			t.Run("MaintainerNamespaceDeny", func(t *testing.T) {
				t.Parallel()
				testKyvernoMaintainerNamespaceDeny(t, cluster, maintainer, z)
			})
			t.Run("MaintainerInfralibZoneDeny", func(t *testing.T) {
				t.Parallel()
				testKyvernoMaintainerInfralibZoneDeny(t, cluster, maintainer)
			})
		}
	})
}

// groupRoleKubectlOptions returns the contributor and maintainer of group mode, nil where one is not
// available. On EKS they sign in as the role IAM users; other clusters accept no AWS IAM keys, so
// they impersonate the contributor and maintainer groups the policies match on.
func groupRoleKubectlOptions(t *testing.T, cluster *terrak8s.KubectlOptions, z testZones) (contributor, maintainer *terrak8s.KubectlOptions) {
	if z.Cloud() != cloudAWS {
		return impersonatedKubectlOptions(t, cluster, GroupRoleTestUser, "contributor"),
			impersonatedKubectlOptions(t, cluster, GroupRoleTestUser, "maintainer")
	}
	if keyID, secret := os.Getenv(ContributorKeyIDEnv), os.Getenv(ContributorSecretEnv); keyID != "" && secret != "" {
		contributor = roleKubectlOptions(t, cluster, keyID, secret)
	} else {
		t.Logf("SKIPPING ContributorDeny: %s OR %s ENV VARS NOT SET", ContributorKeyIDEnv, ContributorSecretEnv)
	}
	if keyID, secret := os.Getenv(MaintainerKeyIDEnv), os.Getenv(MaintainerSecretEnv); keyID != "" && secret != "" {
		maintainer = roleKubectlOptions(t, cluster, keyID, secret)
	} else {
		t.Logf("SKIPPING MaintainerNamespaceDeny AND MaintainerInfralibZoneDeny: %s OR %s ENV VARS NOT SET", MaintainerKeyIDEnv, MaintainerSecretEnv)
	}
	return contributor, maintainer
}

// testKyvernoNamespacePodSecurity covers:
//   - platform-apis-zone-namespace-pod-security (ValidatingPolicy)
//   - platform-apis-namespace-add-missing-zone-label (MutatingPolicy)
func testKyvernoNamespacePodSecurity(t *testing.T, cluster *terrak8s.KubectlOptions, z testZones) {
	t.Run("pass: restricted enforce+warn when setting is restricted", func(t *testing.T) {
		t.Parallel()
		const name = "kyverno-psa-restricted"
		t.Cleanup(func() {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", "namespace", name, "--ignore-not-found", "--wait=false")
		})
		_, err := kyvernoApply(t, cluster, nsYAML(t, kyvernoNsData{Name: name, Zone: z.A(), Enforce: "restricted", Warn: "restricted"}))
		assertKyvernoAllowed(t, err)
	})
	t.Run("fail: privileged enforce is denied when setting is restricted", func(t *testing.T) {
		t.Parallel()
		out, err := kyvernoApply(t, cluster, nsYAML(t, kyvernoNsData{Name: "kyverno-psa-priv-enf", Zone: z.A(), Enforce: "privileged", Warn: "restricted"}))
		assertKyvernoDenied(t, out, err)
	})
	t.Run("fail: privileged warn is denied when setting is restricted", func(t *testing.T) {
		t.Parallel()
		out, err := kyvernoApply(t, cluster, nsYAML(t, kyvernoNsData{Name: "kyverno-psa-priv-warn", Zone: z.A(), Enforce: "restricted", Warn: "privileged"}))
		assertKyvernoDenied(t, out, err)
	})
	t.Run("pass: baseline enforce+warn are allowed when setting is baseline", func(t *testing.T) {
		t.Parallel()
		const name = "kyverno-psa-baseline"
		t.Cleanup(func() {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", "namespace", name, "--ignore-not-found", "--wait=false")
		})
		_, err := kyvernoApply(t, cluster, nsYAML(t, kyvernoNsData{Name: name, Zone: z.A(), Enforce: "baseline", Warn: "baseline"}))
		assertKyvernoAllowed(t, err)
	})
	// The test cluster has several zones. oracle_biz labels its OCI Zone tenancy.entigo.com/default-zone,
	// the other environments label none.
	defaultZones, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "get", ZoneKind,
		"-l", "tenancy.entigo.com/default-zone=true", "-o", "jsonpath={.items[*].metadata.name}")
	require.NoError(t, err, "list default zones")
	if defaultZone := strings.Fields(defaultZones); len(defaultZone) == 0 {
		t.Run("fail: namespace without zone label is denied with several zones and no default zone", func(t *testing.T) {
			t.Parallel()
			out, err := kyvernoApply(t, cluster, nsYAML(t, kyvernoNsData{Name: "kyverno-no-zone-test", Enforce: "restricted", Warn: "restricted"}))
			assertKyvernoDenied(t, out, err)
		})
	} else {
		t.Run("pass: namespace without zone label joins the default zone", func(t *testing.T) {
			t.Parallel()
			const name = "kyverno-no-zone-test"
			t.Cleanup(func() {
				_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", "namespace", name, "--ignore-not-found", "--wait=false")
			})
			_, err := kyvernoApply(t, cluster, nsYAML(t, kyvernoNsData{Name: name, Enforce: "restricted", Warn: "restricted"}))
			assertKyvernoAllowed(t, err)
			zone, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "get", "namespace", name,
				"-o", `jsonpath={.metadata.labels['tenancy\.entigo\.com/zone']}`)
			require.NoError(t, err)
			require.Equal(t, defaultZone[0], zone, "namespace %s zone label", name)
		})
	}
	t.Run("fail: zone label referencing non-existent zone is denied", func(t *testing.T) {
		t.Parallel()
		out, err := kyvernoApply(t, cluster, nsYAML(t, kyvernoNsData{Name: "kyverno-bad-zone", Zone: "non-existent-zone-xyz", Enforce: "restricted", Warn: "restricted"}))
		assertKyvernoDenied(t, out, err)
	})
	t.Run("pass: system namespace kube-system is excluded", func(t *testing.T) {
		t.Parallel()
		_, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "apply", "-f",
			writeTempYAML(t, nsYAML(t, kyvernoNsData{Name: "kube-system", Enforce: "privileged", Warn: "privileged"})),
			"--dry-run=server")
		assertKyvernoAllowed(t, err)
	})
}

// testKyvernoContributorDeny covers platform-apis-zone-namespace-contributor-deny (ValidatingPolicy).
// Contributors are denied all namespace operations regardless of operation type.
// Uses real AWS credentials to authenticate as a contributor IAM identity.
func testKyvernoContributorDeny(t *testing.T, contributor *terrak8s.KubectlOptions, z testZones) {
	t.Run("fail: contributor cannot create a namespace", func(t *testing.T) {
		t.Parallel()
		out, err := kyvernoApply(t, contributor, nsYAML(t, kyvernoNsData{Name: "kyverno-contrib-create", Zone: z.A(), Enforce: "restricted", Warn: "restricted"}))
		assertForbidden(t, out, err)
	})
	t.Run("fail: contributor cannot update a namespace", func(t *testing.T) {
		t.Parallel()
		out, err := terrak8s.RunKubectlAndGetOutputE(t, contributor, "patch", "namespace", KyvernoTestNSName,
			"--type", "merge", "-p", `{"metadata":{"annotations":{"kyverno.io/test":"true"}}}`)
		assertForbidden(t, out, err)
	})
	t.Run("fail: contributor cannot delete a namespace", func(t *testing.T) {
		t.Parallel()
		out, err := terrak8s.RunKubectlAndGetOutputE(t, contributor, "delete", "namespace", KyvernoTestNSName)
		assertForbidden(t, out, err)
	})
}

// testKyvernoMaintainerNamespaceDeny covers platform-apis-zone-namespace-maintainer-deny (ValidatingPolicy).
// Maintainers cannot create or update namespaces carrying the infralib zone label.
func testKyvernoMaintainerNamespaceDeny(t *testing.T, cluster, maintainer *terrak8s.KubectlOptions, z testZones) {
	t.Run("fail: maintainer cannot create namespace with infralib zone", func(t *testing.T) {
		t.Parallel()
		out, err := kyvernoApply(t, maintainer, nsYAML(t, kyvernoNsData{Name: "kyverno-maint-infralib", Zone: "infralib", Enforce: "restricted", Warn: "restricted"}))
		assertKyvernoDenied(t, out, err)
	})
	t.Run("fail: maintainer cannot update namespace with infralib zone", func(t *testing.T) {
		t.Parallel()
		out, err := terrak8s.RunKubectlAndGetOutputE(t, maintainer, "patch", "namespace", KyvernoTestNSName,
			"--type", "merge", "-p", `{"metadata":{"labels":{"tenancy.entigo.com/zone":"infralib"}}}`)
		assertKyvernoDenied(t, out, err)
	})
	t.Run("pass: maintainer can create namespace without infralib zone", func(t *testing.T) {
		t.Parallel()
		const name = "kyverno-maint-ok"
		t.Cleanup(func() {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", "namespace", name, "--ignore-not-found", "--wait=false")
		})
		_, err := kyvernoApply(t, maintainer, nsYAML(t, kyvernoNsData{Name: name, Zone: z.A(), Enforce: "restricted", Warn: "restricted"}))
		assertKyvernoAllowed(t, err)
	})
}

// testKyvernoMaintainerInfralibZoneDeny covers platform-apis-zone-maintainer-infralib-zone-deny (ValidatingPolicy).
// Maintainers cannot create or update the Zone named "infralib".
func testKyvernoMaintainerInfralibZoneDeny(t *testing.T, cluster, maintainer *terrak8s.KubectlOptions) {
	t.Run("fail: maintainer cannot create the infralib zone", func(t *testing.T) {
		t.Parallel()
		out, err := kyvernoApply(t, maintainer, zoneYAML(t, kyvernoZoneData{Name: "infralib"}))
		assertKyvernoDenied(t, out, err)
	})
	t.Run("fail: maintainer cannot update the infralib zone", func(t *testing.T) {
		t.Parallel()
		existing, _ := terrak8s.RunKubectlAndGetOutputE(t, cluster, "get", ZoneKind, "infralib",
			"--ignore-not-found", "-o", "jsonpath={.metadata.name}")
		if strings.TrimSpace(existing) == "" {
			t.Skip("infralib zone does not exist in cluster, skipping UPDATE test")
		}
		out, err := terrak8s.RunKubectlAndGetOutputE(t, maintainer, "patch", ZoneKind, "infralib",
			"--type", "merge", "-p", `{"metadata":{"annotations":{"kyverno.io/test":"true"}}}`)
		assertKyvernoDenied(t, out, err)
	})
	t.Run("pass: maintainer can create a non-infralib zone", func(t *testing.T) {
		t.Parallel()
		const name = "kyverno-maint-zone"
		t.Cleanup(func() {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", ZoneKind, name, "--ignore-not-found", "--wait=false")
		})
		_, err := kyvernoApply(t, maintainer, zoneYAML(t, kyvernoZoneData{Name: name}))
		assertKyvernoAllowed(t, err)
	})
}

// testKyvernoZoneDeletionCheck covers platform-apis-zone-deletion-check-namespaces (ValidatingPolicy).
func testKyvernoZoneDeletionCheck(t *testing.T, cluster *terrak8s.KubectlOptions, z testZones) {
	t.Run("fail: zone deletion blocked when namespaces still attached", func(t *testing.T) {
		t.Parallel()
		out, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", ZoneKind, z.A())
		assertKyvernoDenied(t, out, err)
	})
	t.Run("pass: zone deletion allowed when no namespaces attached", func(t *testing.T) {
		t.Parallel()
		const name = "kyverno-del-test"
		applyFile(t, cluster, writeTempYAML(t, zoneYAML(t, kyvernoZoneData{Name: name})))
		t.Cleanup(func() {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", ZoneKind, name, "--ignore-not-found", "--wait=false")
		})
		_, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", ZoneKind, name)
		assertKyvernoAllowed(t, err)
	})
}

// testKyvernoZoneNamespaceOwnership covers platform-apis-zone-namespace-ownership (ValidatingPolicy).
func testKyvernoZoneNamespaceOwnership(t *testing.T, cluster *terrak8s.KubectlOptions, z testZones) {
	t.Run("fail: cannot create default zone", func(t *testing.T) {
		t.Parallel()
		out, err := kyvernoApply(t, cluster, zoneYAML(t, kyvernoZoneData{Name: "default"}))
		assertKyvernoDenied(t, out, err)
	})
	t.Run("fail: cannot claim namespace owned by another zone", func(t *testing.T) {
		t.Parallel()
		out, err := kyvernoApply(t, cluster, zoneYAML(t, kyvernoZoneData{Name: "kyverno-owner-test", Namespaces: []string{KyvernoTestNSName}}))
		assertKyvernoDenied(t, out, err)
	})
	t.Run("fail: cannot claim namespace without zone label", func(t *testing.T) {
		t.Parallel()
		out, err := kyvernoApply(t, cluster, zoneYAML(t, kyvernoZoneData{Name: "kyverno-steal-test", Namespaces: []string{"kube-system"}}))
		assertKyvernoDenied(t, out, err)
	})
	t.Run("pass: zone can manage its own namespace", func(t *testing.T) {
		t.Parallel()
		original, _ := terrak8s.RunKubectlAndGetOutputE(t, cluster, "get", ZoneKind, z.A(),
			"-o", "jsonpath={.spec.namespaces}")
		t.Cleanup(func() {
			restore := strings.TrimSpace(original)
			if restore == "" || restore == "null" {
				restore = "null"
			}
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "patch", ZoneKind, z.A(),
				"--type", "merge", "-p", fmt.Sprintf(`{"spec":{"namespaces":%s}}`, restore))
		})
		_, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "patch", ZoneKind, z.A(),
			"--type", "merge", "-p", fmt.Sprintf(`{"spec":{"namespaces":[{"name":%q}]}}`, z.AApps()))
		assertKyvernoAllowed(t, err)
	})
}

// testKyvernoZoneNamespaceDeletionCheckResources covers platform-apis-zone-namespace-deletion-check-resources (ValidatingPolicy).
func testKyvernoZoneNamespaceDeletionCheckResources(t *testing.T, cluster *terrak8s.KubectlOptions, z testZones) {
	// A Repository is the protected kind this test can create without a cloud database behind it
	if _, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "get", "crd", "repositories.artifact.entigo.com"); err != nil {
		t.Skip("the Repository kind is not installed, no protected kind to keep the namespace with")
	}
	applyFile(t, cluster, writeTempYAML(t, nsYAML(t, kyvernoNsData{
		Name: KyvernoTestTmpNSName, Zone: z.A(), Enforce: "baseline", Warn: "baseline",
	})))
	applyFile(t, cluster, writeTempYAML(t, repositoryYAML(t, kyvernoRepositoryData{
		Name: KyvernoTestRepositoryName, Namespace: KyvernoTestTmpNSName,
	})))

	t.Run("fail: cannot delete namespace with repository", func(t *testing.T) {
		out, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", "namespace", KyvernoTestTmpNSName)
		assertKyvernoDenied(t, out, err)
	})

	tmpNSOpts := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, KyvernoTestTmpNSName)
	patchDeletionProtectionIfEnabled(t, tmpNSOpts, RepositoryKind, KyvernoTestRepositoryName)
	cleanupDeleteAndWait(t, tmpNSOpts, RepositoryKind, KyvernoTestRepositoryName, 30)

	t.Run("pass: can delete empty namespace", func(t *testing.T) {
		_, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", "namespace", KyvernoTestTmpNSName)
		assertKyvernoAllowed(t, err)
	})
}

// testKyvernoAppsNamespaceRestriction covers platform-apis-zone-apps-namespace-restriction (ValidatingPolicy).
// In a namespace labeled tenancy.entigo.com/only-argocd-apps=true, only ArgoCD Application/ApplicationSet
// and rbac Role/RoleBinding may be created or updated; everything else is denied.
//
// The zone's own apps namespace is used, because tenancy.entigo.com/only-argocd-apps belongs to that
// namespace alone. A test namespace carrying the label is a namespace the Zone composition still
// composes NetworkPolicies into, which its own policy then denies, leaving the Zone unable to sync.
func testKyvernoAppsNamespaceRestriction(t *testing.T, cluster *terrak8s.KubectlOptions, z testZones) {
	appsNS := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, z.AApps())

	t.Run("fail: Service denied in apps namespace", func(t *testing.T) {
		t.Parallel()
		out, err := kyvernoApply(t, cluster, fmt.Sprintf(`apiVersion: v1
kind: Service
metadata:
  name: kyverno-svc-deny
  namespace: %s
spec:
  ports:
  - port: 80`, z.AApps()))
		assertKyvernoDenied(t, out, err)
	})
	t.Run("pass: ConfigMap allowed in apps namespace", func(t *testing.T) {
		t.Parallel()
		const name = "kyverno-apps-cm-allow"
		t.Cleanup(func() {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, appsNS, "delete", "configmap", name, "--ignore-not-found", "--wait=false")
		})
		_, err := kyvernoApply(t, cluster, configMapYAML(t, kyvernoConfigMapData{
			Name: name, Namespace: z.AApps(),
		}))
		assertKyvernoAllowed(t, err)
	})
	t.Run("pass: Role allowed in apps namespace", func(t *testing.T) {
		t.Parallel()
		const name = "kyverno-apps-role"
		t.Cleanup(func() {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, appsNS, "delete", "role", name, "--ignore-not-found", "--wait=false")
		})
		_, err := kyvernoApply(t, cluster, roleYAML(t, kyvernoRoleData{
			Name: name, Namespace: z.AApps(),
		}))
		assertKyvernoAllowed(t, err)
	})
	t.Run("pass: ArgoCD Application allowed in apps namespace", func(t *testing.T) {
		t.Parallel()
		const (
			appName = "kyverno-apps-argo"
			destNS  = "kyverno-apps-argo-dest"
		)
		t.Cleanup(func() {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, appsNS, "delete", "application", appName, "--ignore-not-found", "--wait=false")
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", "namespace", destNS, "--ignore-not-found", "--wait=false")
		})
		_, err := kyvernoApply(t, cluster, argoAppYAML(t, kyvernoArgoAppData{
			Name: appName, Namespace: z.AApps(), DestNamespace: destNS, Project: z.A(),
		}))
		assertKyvernoAllowed(t, err)
	})
	t.Run("pass: ConfigMap in non-restricted namespace is unaffected", func(t *testing.T) {
		t.Parallel()
		const name = "kyverno-cm-allowed"
		nonRestrictedNS := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, KyvernoTestNSName)
		t.Cleanup(func() {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, nonRestrictedNS, "delete", "configmap", name, "--ignore-not-found", "--wait=false")
		})
		_, err := kyvernoApply(t, cluster, configMapYAML(t, kyvernoConfigMapData{
			Name: name, Namespace: KyvernoTestNSName,
		}))
		assertKyvernoAllowed(t, err)
	})
}

// testKyvernoPodNodeSelector covers the per-namespace <zone>-<namespace>-validate-nodeselector
// ValidatingPolicy the zone composition generates: a pod may only select the zone's own pools
// or the zone itself.
//
// The add-nodeselector MutatingPolicy runs first and adds the namespace's own key when the pod
// does not carry it, and that key alone satisfies the validation. So every deny case has to set
// the key the namespace would add: b1 carries a pool, so tenancy.entigo.com/zone-pool is always
// present in the selector under test and the validation sees it as written.
func testKyvernoPodNodeSelector(t *testing.T, cluster *terrak8s.KubectlOptions, z testZones) {
	b1 := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, ZoneBPoolNamespace)
	waitNamespacePoliciesReady(t, cluster, z.B(), ZoneBPoolNamespace)
	if t.Failed() {
		return
	}

	// A denied pod leaves nothing behind. The delete is for a regression that lets one through,
	// so a broken policy does not also leave an unschedulable pod in b1.
	applyPod := func(t *testing.T, name string, nodeSelector map[string]string) (string, error) {
		t.Helper()
		t.Cleanup(func() {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, b1, "delete", "pod", name, "--ignore-not-found", "--wait=false")
		})
		return kyvernoApply(t, b1, podYAML(t, kyvernoPodData{
			Name: name, Namespace: ZoneBPoolNamespace, NodeSelector: nodeSelector,
		}))
	}
	assertNodeSelectorDenied := func(t *testing.T, out string, err error) {
		t.Helper()
		assertKyvernoDenied(t, out, err)
		require.Contains(t, out+" "+err.Error(), "nodeSelector",
			"the denial should come from the validate-nodeselector policy; output: %s", out)
	}

	t.Run("fail: pod cannot select another zone's pool", func(t *testing.T) {
		t.Parallel()
		out, err := applyPod(t, "kyverno-nodeselector-other-zone-pool",
			map[string]string{"tenancy.entigo.com/zone-pool": z.PoolA()})
		assertNodeSelectorDenied(t, out, err)
	})
	t.Run("fail: pod cannot select another zone and its pool", func(t *testing.T) {
		t.Parallel()
		out, err := applyPod(t, "kyverno-nodeselector-other-zone", map[string]string{
			"tenancy.entigo.com/zone":      z.A(),
			"tenancy.entigo.com/zone-pool": z.PoolA(),
		})
		assertNodeSelectorDenied(t, out, err)
	})
	t.Run("pass: pod can select its own zone's pool", func(t *testing.T) {
		t.Parallel()
		_, err := applyPod(t, "kyverno-nodeselector-own-pool",
			map[string]string{"tenancy.entigo.com/zone-pool": z.PoolB()})
		assertKyvernoAllowed(t, err)
	})
	// With taintZoneNodes the Zone's nodes carry the Zone taint and its pods get the toleration,
	// without it neither exists. Both are polled: the first run after the flag is turned on starts
	// while the node group and the policy are still being updated.
	t.Run("pass: pod tolerates the taint of its zone's nodes", func(t *testing.T) {
		t.Parallel()
		const name, key = "kyverno-zone-toleration", "tenancy.entigo.com/zone"
		toleration := corev1.Toleration{Key: key, Operator: corev1.TolerationOpEqual, Value: z.B(), Effect: corev1.TaintEffectNoSchedule}
		_, err := retry.DoWithRetryE(t, "Zone toleration on a new pod", 30, 10*time.Second, func() (string, error) {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, b1, "delete", "pod", name, "--ignore-not-found")
			if out, err := applyPod(t, name, map[string]string{"tenancy.entigo.com/zone-pool": z.PoolB()}); err != nil {
				return out, err
			}
			pod, err := terrak8s.GetPodE(t, b1, name)
			if err != nil {
				return "", err
			}
			if slices.Contains(pod.Spec.Tolerations, toleration) != z.taintNodes {
				return "", fmt.Errorf("tolerations %v, Zone toleration wanted: %t", pod.Spec.Tolerations, z.taintNodes)
			}
			return "", nil
		})
		require.NoError(t, err)
		_, err = retry.DoWithRetryE(t, "Zone taint on the nodes", 60, 10*time.Second, func() (string, error) {
			nodes, err := terrak8s.GetNodesByFilterE(t, cluster, metav1.ListOptions{LabelSelector: key + "=" + z.B()})
			if err != nil {
				return "", err
			}
			if len(nodes) == 0 {
				return "", fmt.Errorf("no nodes labelled %s=%s", key, z.B())
			}
			for _, node := range nodes {
				tainted := slices.ContainsFunc(node.Spec.Taints, func(taint corev1.Taint) bool {
					return taint.Key == key && taint.Value == z.B() && taint.Effect == corev1.TaintEffectNoSchedule
				})
				if tainted != z.taintNodes {
					return "", fmt.Errorf("node %s taints %v, Zone taint wanted: %t", node.Name, node.Spec.Taints, z.taintNodes)
				}
			}
			return "", nil
		})
		require.NoError(t, err)
		if z.taintNodes {
			// Scheduled, so the toleration matches the taint. Not Running: the image of the
			// template cannot be pulled where the outgoing traffic is closed.
			_, err = retry.DoWithRetryE(t, "pod scheduled on the tainted nodes", 30, 10*time.Second, func() (string, error) {
				pod, err := terrak8s.GetPodE(t, b1, name)
				if err != nil {
					return "", err
				}
				if pod.Spec.NodeName == "" {
					return "", fmt.Errorf("pod %s/%s is not scheduled: %v", b1.Namespace, name, pod.Status.Conditions)
				}
				return pod.Spec.NodeName, nil
			})
			require.NoError(t, err)
		}
	})
}

// testKyvernoNamespaceArgoCDMetadata covers platform-apis-namespace-argocd-metadata (MutatingPolicy).
// The labels and annotations an Application declares under managedNamespaceMetadata have to reach
// the destination namespace, while the keys the namespace policies own are ignored. The patch is
// applied in the background, so every check polls.
func testKyvernoNamespaceArgoCDMetadata(t *testing.T, cluster *terrak8s.KubectlOptions, z testZones) {
	kyvernoNSOpts := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, KyvernoTestNSName)

	const (
		appName     = "kyverno-metadata-test"
		generatedNS = "kyverno-metadata-ns"
	)
	t.Cleanup(func() {
		_, _ = terrak8s.RunKubectlAndGetOutputE(t, kyvernoNSOpts, "delete", "application", appName, "--ignore-not-found", "--wait=false")
		_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", "namespace", generatedNS, "--ignore-not-found", "--wait=false")
	})

	// The metadata is applied from the Application's CREATE event, so leftovers from an interrupted
	// run have to go first. Applying over an existing Application is an update, which is picked up
	// by the periodic refresh instead and would not land inside the window this test waits.
	_, _ = terrak8s.RunKubectlAndGetOutputE(t, kyvernoNSOpts, "delete", "application", appName, "--ignore-not-found")
	_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", "namespace", generatedNS, "--ignore-not-found")
	waitResourceGone(t, cluster, "namespace", generatedNS, 24, 5*time.Second)

	applyFile(t, cluster, writeTempYAML(t, argoAppYAML(t, kyvernoArgoAppData{
		Name: appName, Namespace: KyvernoTestNSName, DestNamespace: generatedNS, Project: z.A(),
		NamespaceLabels: map[string]string{
			"team":            "platform",
			"istio-injection": "enabled",
			// Owned by the namespace policies, an Application may not decide it.
			"tenancy.entigo.com/zone": "infralib",
			// Allowed, the Pool picks one of the zone's own NodeGroups. "default" is a pool of
			// zone "a", so the nodeSelector the zone generates from it stays valid.
			"tenancy.entigo.com/pool": "default",
			// Allowed, because it is stricter than the zone's podSecurity level.
			"pod-security.kubernetes.io/enforce": "restricted",
		},
		NamespaceAnnotations: map[string]string{"owner": "ops"},
	})))

	waitResourceExists(t, cluster, "namespace", generatedNS, 12, 5*time.Second)
	waitFieldEquals(t, cluster, "namespace", generatedNS, ".metadata.labels.team", "platform", 24, 5*time.Second)
	waitFieldEquals(t, cluster, "namespace", generatedNS, `.metadata.labels['istio-injection']`, "enabled", 24, 5*time.Second)
	waitFieldEquals(t, cluster, "namespace", generatedNS, ".metadata.annotations.owner", "ops", 24, 5*time.Second)
	waitFieldEquals(t, cluster, "namespace", generatedNS,
		`.metadata.labels['tenancy\.entigo\.com/zone']`, z.A(), 24, 5*time.Second)
	waitFieldEquals(t, cluster, "namespace", generatedNS,
		`.metadata.labels['tenancy\.entigo\.com/pool']`, "default", 24, 5*time.Second)

	waitFieldEquals(t, cluster, "namespace", generatedNS,
		`.metadata.labels['pod-security\.kubernetes\.io/enforce']`, "restricted", 24, 5*time.Second)

	t.Run("fail: a looser pod security label is denied on the application", func(t *testing.T) {
		out, err := kyvernoApply(t, cluster, argoAppYAML(t, kyvernoArgoAppData{
			Name: "kyverno-metadata-loose", Namespace: KyvernoTestNSName, DestNamespace: generatedNS,
			Project:         z.A(),
			NamespaceLabels: map[string]string{"pod-security.kubernetes.io/enforce": "privileged"},
		}))
		assertKyvernoDenied(t, out, err)
	})

	// Everything above rode in on the Application's CREATE event. An edit to an existing
	// Application has no CREATE to ride on and can only arrive through the periodic refresh, so
	// this is the one check that covers the GlobalContextEntry heartbeat and the sweep its status
	// write starts. Without it a broken sweep is invisible, the create path keeps working.
	t.Run("pass: an edit to an existing application is picked up by the refresh", func(t *testing.T) {
		refresh := getField(t, cluster, "globalcontextentry", MetadataSyncEntryName, ".spec.apiCall.refreshInterval")
		if refresh != MetadataSyncTestInterval {
			t.Skipf("metadata sync refreshInterval is %q, this test only waits out the %q the test environments configure",
				refresh, MetadataSyncTestInterval)
		}

		patchResource(t, kyvernoNSOpts, "application", appName,
			`{"spec":{"syncPolicy":{"managedNamespaceMetadata":{"labels":{"sweep":"applied"},"annotations":{"owner":"sre"}}}}}`)

		// A key that is new and a value that changed, the refresh has to carry both. Three minutes
		// against a one minute interval: the edit can land just after a refresh, and the
		// UpdateRequest that refresh creates is then processed asynchronously.
		waitFieldEquals(t, cluster, "namespace", generatedNS, ".metadata.labels.sweep", "applied", 36, 5*time.Second)
		waitFieldEquals(t, cluster, "namespace", generatedNS, ".metadata.annotations.owner", "sre", 36, 5*time.Second)
	})
}

// testKyvernoGenerateNamespaceFromArgoApp covers generate-namespace-from-argocd-app (GeneratingPolicy).
// Creates real ArgoCD Application objects and verifies Kyverno generates (or does not generate)
// the destination namespace based on the AppProject.
func testKyvernoGenerateNamespaceFromArgoApp(t *testing.T, cluster *terrak8s.KubectlOptions, z testZones) {
	kyvernoNSOpts := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, KyvernoTestNSName)

	t.Run("pass: ArgoApp generates namespace", func(t *testing.T) {
		const (
			appName     = "kyverno-generate-test"
			generatedNS = "kyverno-generated-ns"
		)
		t.Cleanup(func() {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, kyvernoNSOpts, "delete", "application", appName, "--ignore-not-found", "--wait=false")
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", "namespace", generatedNS, "--ignore-not-found", "--wait=false")
		})
		applyFile(t, cluster, writeTempYAML(t, argoAppYAML(t, kyvernoArgoAppData{
			Name: appName, Namespace: KyvernoTestNSName, DestNamespace: generatedNS, Project: z.A(),
		})))
		waitResourceExists(t, cluster, "namespace", generatedNS, 12, 5*time.Second)
	})

	t.Run("pass: ArgoApp with infralib project does not generate namespace", func(t *testing.T) {
		const (
			appName    = "kyverno-infralib-test"
			infralibNS = "kyverno-infralib-gen"
		)
		t.Cleanup(func() {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, kyvernoNSOpts, "delete", "application", appName, "--ignore-not-found", "--wait=false")
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", "namespace", infralibNS, "--ignore-not-found", "--wait=false")
		})
		applyFile(t, cluster, writeTempYAML(t, argoAppYAML(t, kyvernoArgoAppData{
			Name: appName, Namespace: KyvernoTestNSName, DestNamespace: infralibNS, Project: "infralib",
		})))
		time.Sleep(20 * time.Second)
		existing, _ := terrak8s.RunKubectlAndGetOutputE(t, cluster, "get", "namespace", infralibNS,
			"--ignore-not-found", "-o", "jsonpath={.metadata.name}")
		require.Empty(t, strings.TrimSpace(existing),
			"namespace %q should not be generated for infralib project app", infralibNS)
	})
}

func testKyvernoAuthz(t *testing.T, cluster *terrak8s.KubectlOptions, a zoneAuthz, z testZones) {
	waitAuthzGrantsRendered(t, cluster)
	if t.Failed() {
		return
	}
	contributor := impersonatedKubectlOptions(t, cluster, AuthzTestUser, oidcGroup(a.zoneEntry("contributor", z.A())))
	maintainer := impersonatedKubectlOptions(t, cluster, AuthzTestUser, oidcGroup(a.zoneEntry("zone-maintainer", z.A())))
	t.Run("ContributorDeny", func(t *testing.T) {
		t.Parallel()
		testKyvernoContributorDeny(t, contributor, z)
	})
	t.Run("MaintainerNamespaceZone", func(t *testing.T) {
		t.Parallel()
		testKyvernoAuthzMaintainerNamespace(t, cluster, maintainer, z)
	})
	t.Run("MaintainerZone", func(t *testing.T) {
		t.Parallel()
		testKyvernoAuthzMaintainerZone(t, cluster, maintainer, z)
	})
}

func testKyvernoAuthzMaintainerNamespace(t *testing.T, cluster, maintainer *terrak8s.KubectlOptions, z testZones) {
	t.Run("fail: maintainer cannot move a namespace to a zone it does not maintain", func(t *testing.T) {
		out, err := terrak8s.RunKubectlAndGetOutputE(t, maintainer, "patch", "namespace", KyvernoTestNSName,
			"--type", "merge", "-p", fmt.Sprintf(`{"metadata":{"labels":{"tenancy.entigo.com/zone":"%s"}}}`, z.B()))
		assertKyvernoDenied(t, out, err)
	})
	t.Run("fail: maintainer cannot move a namespace to the infralib zone", func(t *testing.T) {
		out, err := terrak8s.RunKubectlAndGetOutputE(t, maintainer, "patch", "namespace", KyvernoTestNSName,
			"--type", "merge", "-p", `{"metadata":{"labels":{"tenancy.entigo.com/zone":"infralib"}}}`)
		assertKyvernoDenied(t, out, err)
	})
	t.Run("pass: maintainer can create a namespace in its zone", func(t *testing.T) {
		const name = "kyverno-authz-maint"
		t.Cleanup(func() {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", "namespace", name, "--ignore-not-found", "--wait=false")
		})
		out, err := kyvernoApply(t, maintainer, nsYAML(t, kyvernoNsData{Name: name, Zone: z.A(), Enforce: "restricted", Warn: "restricted"}))
		require.NoError(t, err, "maintainer could not create namespace %s in zone %s: %s", name, z.A(), out)
	})
	t.Run("fail: maintainer cannot create a namespace in a zone it does not maintain", func(t *testing.T) {
		const name = "kyverno-authz-maint-b"
		t.Cleanup(func() {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", "namespace", name, "--ignore-not-found", "--wait=false")
		})
		out, err := kyvernoApply(t, maintainer, nsYAML(t, kyvernoNsData{Name: name, Zone: z.B(), Enforce: "restricted", Warn: "restricted"}))
		assertKyvernoDenied(t, out, err)
	})
	t.Run("pass: maintainer can change a namespace in its zone", func(t *testing.T) {
		t.Cleanup(func() {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "annotate", "namespace", KyvernoTestNSName, "kyverno.io/authz-test-")
		})
		out, err := terrak8s.RunKubectlAndGetOutputE(t, maintainer, "annotate", "namespace", KyvernoTestNSName,
			"kyverno.io/authz-test=true", "--overwrite")
		require.NoError(t, err, "maintainer could not annotate %s: %s", KyvernoTestNSName, out)
	})
}

func testKyvernoAuthzMaintainerZone(t *testing.T, cluster, maintainer *terrak8s.KubectlOptions, z testZones) {
	t.Run("pass: maintainer can change its zone", func(t *testing.T) {
		t.Cleanup(func() {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "annotate", ZoneKind, z.A(), "kyverno.io/authz-test-")
		})
		out, err := terrak8s.RunKubectlAndGetOutputE(t, maintainer, "annotate", ZoneKind, z.A(),
			"kyverno.io/authz-test=true", "--overwrite")
		require.NoError(t, err, "maintainer could not annotate zone %s: %s", z.A(), out)
	})
	t.Run("fail: maintainer cannot change another zone", func(t *testing.T) {
		out, err := terrak8s.RunKubectlAndGetOutputE(t, maintainer, "annotate", ZoneKind, z.B(),
			"kyverno.io/authz-test=true", "--overwrite")
		assertForbidden(t, out, err)
	})
	t.Run("fail: maintainer cannot give its zone cluster permissions", func(t *testing.T) {
		t.Cleanup(func() {
			_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "patch", ZoneKind, z.A(),
				"--type", "merge", "-p", `{"spec":{"clusterPermissions":null}}`)
		})
		out, err := terrak8s.RunKubectlAndGetOutputE(t, maintainer, "patch", ZoneKind, z.A(),
			"--type", "merge", "-p", `{"spec":{"clusterPermissions":true}}`)
		assertKyvernoDenied(t, out, err)
	})
}
