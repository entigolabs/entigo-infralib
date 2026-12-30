package test

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	terrak8s "github.com/gruntwork-io/terratest/modules/k8s"
	"github.com/gruntwork-io/terratest/modules/retry"
	"github.com/stretchr/testify/require"
)

// testPostgreSQLClusterOCI creates a standalone PostgreSQLCluster on OCI Database with PostgreSQL
// and checks what a team relies on: the fields refused until they are implemented, the status, the
// admin Secret, a connection from a workload, deletion protection, and a user and a database on it.
func testPostgreSQLClusterOCI(t *testing.T, cluster *terrak8s.KubectlOptions) {
	t.Run("packages", func(t *testing.T) {
		checkPlatformApisHaveRequiredPackages(t, cluster, PostgreSQLClusterConfigurationName, DatabaseFunctionName)
	})
	if t.Failed() {
		return
	}
	ns := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, PostgreSQLClusterNamespace)
	// A cancelled run skips its cleanup and leaves the cluster and its DB system in the shared
	// environment, where a run on main can then remove their provider; they go first.
	if _, err := terrak8s.RunKubectlAndGetOutputE(t, ns, "get", PostgreSQLClusterKind, PostgreSQLClusterName); err == nil {
		cleanupPostgreSQLClusterOCI(t, cluster, ns)
	}
	t.Cleanup(func() { cleanupPostgreSQLClusterOCI(t, cluster, ns) })

	// The Zone stays between runs, so only a first run waits for its node.
	t.Run("zone", func(t *testing.T) {
		applyTemplate(t, cluster, OCIZoneTemplate,
			rolloutZoneData{Name: PostgreSQLClusterZoneName, MemoryGB: OCIZoneMemoryGB, Pools: []string{OCIZonePool}})
		waitSyncedAndReady(t, cluster, ZoneKind, PostgreSQLClusterZoneName, 60, 10*time.Second)
		waitSyncedAndReadyByLabel(t, cluster, OCINodePoolKind, PostgreSQLClusterZoneName, 60, 10*time.Second)
		waitZoneNodesReady(t, cluster, PostgreSQLClusterZoneName)
	})
	if t.Failed() {
		return
	}

	applyFile(t, cluster, "./templates/postgresqlcluster_oci.yaml")
	waitNamespacePoliciesReady(t, cluster, PostgreSQLClusterZoneName, PostgreSQLClusterNamespace)

	t.Run("refused-fields", func(t *testing.T) { testPostgreSQLClusterRefusals(t, ns) })
	t.Run("deletion-protected", func(t *testing.T) {
		// Unset, deletionProtection takes the implementation's default, true.
		testDeletionRejected(t, ns, PostgreSQLClusterKind, PostgreSQLClusterName)
	})

	t.Run("ready", func(t *testing.T) {
		// Creating an OCI DB system takes 15 to 30 minutes.
		waitSyncedAndReady(t, ns, PostgreSQLClusterKind, PostgreSQLClusterName, 120, 30*time.Second)
	})
	if t.Failed() {
		return
	}

	t.Run("status", func(t *testing.T) {
		require.Equal(t, "oci.database.entigo.com/v1alpha1, PostgreSQLOCIConfig",
			getField(t, ns, PostgreSQLClusterKind, PostgreSQLClusterName, ".status.providerConfig.applied"))
		require.Equal(t, "implementation",
			getField(t, ns, PostgreSQLClusterKind, PostgreSQLClusterName, ".status.effective.deletionProtection.source"))
		require.Equal(t, PostgreSQLClusterSecret,
			getField(t, ns, PostgreSQLClusterKind, PostgreSQLClusterName, ".status.connectionSecret"))
		waitFieldNonEmpty(t, ns, PostgreSQLClusterKind, PostgreSQLClusterName, ".status.endpoint.host", 30, 10*time.Second)
		require.True(t, strings.HasPrefix(getField(t, ns, PostgreSQLClusterKind, PostgreSQLClusterName, ".status.version"), "17"))

		db, err := getFirstByLabel(t, ns, OCIDBSystemKind, PostgreSQLClusterName)
		require.NoError(t, err)
		require.Equal(t, "1", getField(t, ns, OCIDBSystemKind, db, ".spec.forProvider.instanceCount"),
			"highAvailability defaults to false: one instance")
	})

	t.Run("version-change-refused", func(t *testing.T) {
		out, err := terrak8s.RunKubectlAndGetOutputE(t, ns, "patch", PostgreSQLClusterKind, PostgreSQLClusterName,
			"--dry-run=server", "--type=merge", "-p", `{"spec":{"version":"18"}}`)
		require.Error(t, err, "a version change must be refused")
		require.Contains(t, out, "version cannot change yet")
	})

	t.Run("db-system-deletion-refused", func(t *testing.T) {
		db, err := getFirstByLabel(t, ns, OCIDBSystemKind, PostgreSQLClusterName)
		require.NoError(t, err)
		out, err := terrak8s.RunKubectlAndGetOutputE(t, ns, "delete", OCIDBSystemKind, db, "--dry-run=server")
		require.Error(t, err, "deleting a protected cluster's DB system must be refused")
		require.Contains(t, out, "protected from deletion")
	})

	t.Run("admin-secret", func(t *testing.T) {
		for _, key := range []string{"endpoint", "port", "username", "password"} {
			v := waitFieldNonEmpty(t, ns, "secret", PostgreSQLClusterSecret, ".data."+key, 30, 10*time.Second)
			raw, err := base64.StdEncoding.DecodeString(v)
			require.NoError(t, err)
			require.NotEmpty(t, raw, "key %s", key)
		}
	})
	if t.Failed() {
		return
	}

	t.Run("connect", func(t *testing.T) { testPostgreSQLClusterConnect(t, cluster, ns) })
	if t.Failed() {
		return
	}

	t.Run("observe", func(t *testing.T) { testPostgreSQLClusterObserve(t, cluster, ns) })

	// Changes to the running cluster, each checked in OCI's own state and by connecting again.
	db, err := getFirstByLabel(t, ns, OCIDBSystemKind, PostgreSQLClusterName)
	require.NoError(t, err)
	patch := func(t *testing.T, kind, name, spec string) {
		t.Helper()
		_, err := terrak8s.RunKubectlAndGetOutputE(t, ns, "patch", kind, name, "--type=merge", "-p", spec)
		require.NoError(t, err)
	}
	atProvider := ".status.atProvider"
	backupPolicy := atProvider + ".managementPolicy[0].backupPolicy[0]"
	// The provider's status can trail OCI by its poll interval, about 10 minutes, after a change.
	const statusRetries = 90

	// The provider applies changes made while it is busy with another once that one is done, so the
	// backup and referenced-config changes run alongside the rest. Passwords change before the DB
	// system ever adds an instance, and users and databases follow the high-availability switch, as
	// a failover or a password change breaks their connections.
	t.Run("parallel-tests", func(t *testing.T) {
		t.Run("passwords-availability-users", func(t *testing.T) {
			t.Parallel()
			t.Run("password-kept", func(t *testing.T) {
				// A deleted password Secret is restored from the admin Secret, so the password does not change.
				before := getField(t, ns, "secret", PostgreSQLClusterSecret, ".data.password")
				secrets, err := terrak8s.RunKubectlAndGetOutputE(t, ns, "get", "secret", "-o", "name")
				require.NoError(t, err)
				var passwordSecret string
				for _, s := range strings.Fields(secrets) {
					if strings.HasPrefix(s, "secret/"+PostgreSQLClusterName+"-admin-password-") {
						passwordSecret = strings.TrimPrefix(s, "secret/")
					}
				}
				require.NotEmpty(t, passwordSecret, "the password Secret was not found")
				_, err = terrak8s.RunKubectlAndGetOutputE(t, ns, "delete", "secret", passwordSecret)
				require.NoError(t, err)
				waitFieldEquals(t, ns, "secret", passwordSecret, ".data.password", before, 30, 10*time.Second)
				require.Equal(t, before, getField(t, ns, "secret", PostgreSQLClusterSecret, ".data.password"))
				testPostgreSQLClusterConnect(t, cluster, ns)
			})

			t.Run("password-edited", func(t *testing.T) {
				// An edited password reaches the admin Secret at once and OCI once the provider is done with
				// any backup change in flight, still before its next poll, about 10 minutes later.
				passwordSecret := strings.TrimPrefix(firstSecret(t, ns, PostgreSQLClusterName+"-admin-password-"), "secret/")
				password := fmt.Sprintf("Edited-%d-x", time.Now().UnixNano())
				_, err := terrak8s.RunKubectlAndGetOutputE(t, ns, "patch", "secret", passwordSecret, "--type=merge",
					"-p", fmt.Sprintf(`{"stringData":{"password":%q}}`, password))
				require.NoError(t, err)
				waitFieldEquals(t, ns, "secret", PostgreSQLClusterSecret, ".data.password",
					base64.StdEncoding.EncodeToString([]byte(password)), 30, 10*time.Second)
				_, err = retry.DoWithRetryE(t, "connect with the edited password", 18, 20*time.Second, func() (string, error) {
					// A refused password fails the client Pod, which postgreSQLClusterConnectE reports as
					// fatal. Here it only means OCI has not applied the password yet, so keep retrying.
					err := postgreSQLClusterConnectE(t, cluster, ns)
					var fatal retry.FatalError
					if errors.As(err, &fatal) {
						return "", fatal.Underlying
					}
					return "", err
				})
				require.NoError(t, err)
			})

			t.Run("high-availability", func(t *testing.T) {
				patch(t, PostgreSQLClusterKind, PostgreSQLClusterName, `{"spec":{"highAvailability":true}}`)
				waitFieldEquals(t, ns, PostgreSQLClusterKind, PostgreSQLClusterName, ".status.highAvailability", "true", 90, 10*time.Second)
				waitFieldEquals(t, ns, OCIDBSystemKind, db, ".spec.forProvider.patchOperations", "", 30, 10*time.Second)
				testPostgreSQLClusterConnect(t, cluster, ns)

				// The instance that stays is the primary the status reported before the removal. The status
				// keeps the removed instance, with the state DELETED.
				primary := waitFieldNonEmpty(t, ns, OCIDBSystemKind, db, atProvider+".primaryDbInstanceId", statusRetries, 10*time.Second)
				patch(t, PostgreSQLClusterKind, PostgreSQLClusterName, `{"spec":{"highAvailability":false}}`)
				waitFieldEquals(t, ns, PostgreSQLClusterKind, PostgreSQLClusterName, ".status.highAvailability", "false", 90, 10*time.Second)
				waitFieldEquals(t, ns, OCIDBSystemKind, db, ".spec.forProvider.patchOperations", "", 30, 10*time.Second)
				waitDBSystemField(t, ns, db, atProvider+`.instances[?(@.state!="DELETED")].id`, primary, statusRetries)
				testPostgreSQLClusterConnect(t, cluster, ns)
			})

			t.Run("users-and-databases", func(t *testing.T) { testPostgreSQLClusterContents(t, cluster, ns) })
		})
		t.Run("backups", func(t *testing.T) {
			t.Parallel()
			t.Run("retention", func(t *testing.T) {
				for _, step := range []struct{ days, field, want string }{
					{"14", ".retentionDays", "14"}, {"0", ".kind", "NONE"}, {"7", ".kind", "DAILY"},
				} {
					patch(t, PostgreSQLClusterKind, PostgreSQLClusterName, `{"spec":{"backup":{"retentionDays":`+step.days+`}}}`)
					waitDBSystemField(t, ns, db, backupPolicy+step.field, step.want, statusRetries)
				}
			})
		})
		t.Run("referenced-config", func(t *testing.T) {
			t.Parallel()
			// Only the referenced PostgreSQLOCIConfig changes; the cluster itself stays as it is.
			patch(t, PostgreSQLOCIConfigKind, PostgreSQLClusterName, `{"spec":{"backupStartHourUTC":4}}`)
			waitFieldEquals(t, ns, OCIDBSystemKind, db, backupPolicy+".backupStart", "04:00", statusRetries, 10*time.Second)
		})
	})
}

// testPostgreSQLClusterObserve observes the suite's DB system from a second cluster.
func testPostgreSQLClusterObserve(t *testing.T, cluster, ns *terrak8s.KubectlOptions) {
	db, err := getFirstByLabel(t, ns, OCIDBSystemKind, PostgreSQLClusterName)
	require.NoError(t, err)
	id := getField(t, ns, OCIDBSystemKind, db, ".status.atProvider.id")
	require.NotEmpty(t, id)
	applyTemplate(t, cluster, "./templates/postgresqlcluster_oci_observed.yaml", struct{ ID string }{id})

	t.Run("ready", func(t *testing.T) {
		waitSyncedAndReady(t, ns, PostgreSQLClusterKind, PostgreSQLClusterObserved, 60, 10*time.Second)
	})
	if t.Failed() {
		return
	}
	t.Run("status", func(t *testing.T) {
		require.Equal(t, getField(t, ns, PostgreSQLClusterKind, PostgreSQLClusterName, ".status.endpoint.host"),
			getField(t, ns, PostgreSQLClusterKind, PostgreSQLClusterObserved, ".status.endpoint.host"))
	})
	t.Run("secret-without-password", func(t *testing.T) {
		for _, key := range []string{"endpoint", "port", "username"} {
			waitFieldNonEmpty(t, ns, "secret", PostgreSQLClusterObservedSecret, ".data."+key, 30, 10*time.Second)
		}
		require.Empty(t, getField(t, ns, "secret", PostgreSQLClusterObservedSecret, ".data.password"))
	})
	t.Run("deleted", func(t *testing.T) {
		_, err := terrak8s.RunKubectlAndGetOutputE(t, ns, "delete", PostgreSQLClusterKind, PostgreSQLClusterObserved, "--wait=false")
		require.NoError(t, err)
		waitGone(t, ns, PostgreSQLClusterKind, PostgreSQLClusterObserved, 30)
		waitSyncedAndReady(t, ns, OCIDBSystemKind, db, 6, 10*time.Second)
		waitSyncedAndReady(t, ns, PostgreSQLClusterKind, PostgreSQLClusterName, 6, 10*time.Second)
	})
}

// testPostgreSQLClusterContents creates a user and a database on the cluster in v1alpha2, logs in
// with the user's own Secret, reads the user through v1alpha1, which the conversion webhook serves,
// and deletes both before the cluster.
func testPostgreSQLClusterContents(t *testing.T, cluster, ns *terrak8s.KubectlOptions) {
	applyFile(t, cluster, "./templates/postgresqlcluster_oci_contents.yaml")

	t.Run("ready", func(t *testing.T) {
		waitSyncedAndReady(t, ns, PostgresqlUserKind, PostgreSQLClusterUser, 30, 10*time.Second)
		waitSyncedAndReady(t, ns, PostgresqlDatabaseKind, PostgreSQLClusterDatabase, 30, 10*time.Second)
	})
	if t.Failed() {
		return
	}

	t.Run("status", func(t *testing.T) {
		waitFieldEquals(t, ns, PostgresqlUserKind, PostgreSQLClusterUser, ".status.connectionSecret",
			PostgreSQLClusterUserSecret, 12, 10*time.Second)
		require.Equal(t, "True",
			getField(t, ns, PostgresqlUserKind, PostgreSQLClusterUser, `.status.conditions[?(@.type=="CloudAccepted")].status`))
	})

	t.Run("v1alpha1", func(t *testing.T) {
		// Today's version names the cluster in instanceRef and keeps clusterRef in an annotation.
		require.Equal(t, PostgreSQLClusterName,
			getField(t, ns, "postgresqlusers.v1alpha1.database.entigo.com", PostgreSQLClusterUser, ".spec.instanceRef.name"))
		require.Equal(t, PostgreSQLClusterName,
			getField(t, ns, "postgresqlusers.v1alpha2.database.entigo.com", PostgreSQLClusterUser, ".spec.clusterRef.name"))
	})

	t.Run("login", func(t *testing.T) {
		logs := runClientPod(t, cluster, ns, PostgreSQLClusterUserClient, "./templates/postgresqlcluster_oci_user_client.yaml")
		require.Equal(t, PostgreSQLClusterUser+":"+PostgreSQLClusterDatabase+":1", logs,
			"the user logs in to its database, which has the extension")
	})

	t.Run("changed", func(t *testing.T) {
		// Changes to the running user and database, written in v1alpha2, reach PostgreSQL.
		for _, p := range [][3]string{
			{"postgresqlusers.v1alpha2.database.entigo.com", PostgreSQLClusterUser, `{"spec":{"createDb":true,"createRole":true}}`},
			{"postgresqldatabases.v1alpha2.database.entigo.com", PostgreSQLClusterDatabase, `{"spec":{"extensions":["uuid-ossp","fuzzystrmatch"]}}`},
		} {
			_, err := terrak8s.RunKubectlAndGetOutputE(t, ns, "patch", p[0], p[1], "--type=merge", "-p", p[2])
			require.NoError(t, err)
		}
		_, err := retry.DoWithRetryE(t, "the changes reach PostgreSQL", 18, 10*time.Second, func() (string, error) {
			logs := runClientPod(t, cluster, ns, PostgreSQLClusterCheck, "./templates/postgresqlcluster_oci_contents_check.yaml")
			if logs != "true:true:1" {
				return "", fmt.Errorf("createdb:createrole:fuzzystrmatch = %q", logs)
			}
			return logs, nil
		})
		require.NoError(t, err)
		waitSyncedAndReady(t, ns, PostgresqlUserKind, PostgreSQLClusterUser, 30, 10*time.Second)
		waitSyncedAndReady(t, ns, PostgresqlDatabaseKind, PostgreSQLClusterDatabase, 30, 10*time.Second)
	})

	remote := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, PostgreSQLClusterRemoteNamespace)
	t.Run("other-namespace", func(t *testing.T) {
		// A user in another namespace of the Zone reaches the cluster through a copy of its admin
		// Secret and writes its login to the Secret it names.
		applyFile(t, cluster, "./templates/postgresqlcluster_oci_remote_user.yaml")
		waitSyncedAndReady(t, remote, PostgresqlUserKind, PostgreSQLClusterRemoteUser, 30, 10*time.Second)
		require.Equal(t, PostgreSQLClusterRemoteSecret,
			getField(t, remote, PostgresqlUserKind, PostgreSQLClusterRemoteUser, ".status.connectionSecret"))
		for _, key := range []string{"username", "password", "endpoint"} {
			waitFieldNonEmpty(t, remote, "secret", PostgreSQLClusterRemoteSecret, ".data."+key, 12, 10*time.Second)
		}
		waitFieldNonEmpty(t, remote, "secret", "user-"+PostgreSQLClusterRemoteUser+"-admin", ".data.password", 12, 10*time.Second)
	})

	t.Run("deleted", func(t *testing.T) {
		_, _ = terrak8s.RunKubectlAndGetOutputE(t, ns, "delete", "pod", PostgreSQLClusterUserClient, PostgreSQLClusterCheck, "--ignore-not-found")
		// Each must go: one whose provider-sql resources cannot drop themselves keeps the cluster.
		for _, o := range []struct {
			opts       *terrak8s.KubectlOptions
			kind, name string
		}{
			{ns, PostgresqlDatabaseKind, PostgreSQLClusterDatabase},
			{ns, PostgresqlUserKind, PostgreSQLClusterUser},
			{remote, PostgresqlUserKind, PostgreSQLClusterRemoteUser},
		} {
			_, err := terrak8s.RunKubectlAndGetOutputE(t, o.opts, "delete", o.kind, o.name, "--cascade=foreground", "--wait=false", "--ignore-not-found")
			require.NoError(t, err)
			waitGone(t, o.opts, o.kind, o.name, 30)
		}
		// Each user's Secret goes with its Role, and the copy of the admin Secret with the user.
		waitGone(t, ns, "secret", PostgreSQLClusterUserSecret, 12)
		waitGone(t, remote, "secret", PostgreSQLClusterRemoteSecret, 12)
		waitGone(t, remote, "secret", "user-"+PostgreSQLClusterRemoteUser+"-admin", 12)
	})
}

// waitGone fails the test unless kind/name is deleted within retries tries 10 seconds apart.
func waitGone(t *testing.T, opts *terrak8s.KubectlOptions, kind, name string, retries int) {
	t.Helper()
	_, err := retry.DoWithRetryE(t, fmt.Sprintf("%s/%s is gone", kind, name), retries, 10*time.Second, func() (string, error) {
		out, err := terrak8s.RunKubectlAndGetOutputE(t, opts, "get", kind, name, "--ignore-not-found", "-o", "jsonpath={.metadata.name}")
		if err != nil || out != "" {
			return "", fmt.Errorf("%s/%s still exists", kind, name)
		}
		return "", nil
	})
	require.NoError(t, err)
}

// runClientPod runs the pod in template to completion and returns its trimmed output; a failed
// pod fails the test with its logs.
func runClientPod(t *testing.T, cluster, ns *terrak8s.KubectlOptions, pod, template string) string {
	t.Helper()
	_, _ = terrak8s.RunKubectlAndGetOutputE(t, ns, "delete", "pod", pod, "--ignore-not-found", "--wait=true")
	applyFile(t, cluster, template)
	_, err := retry.DoWithRetryE(t, pod+" succeeds", 30, 10*time.Second, func() (string, error) {
		phase, err := terrak8s.RunKubectlAndGetOutputE(t, ns, "get", "pod", pod, "-o", "jsonpath={.status.phase}")
		if err != nil {
			return "", err
		}
		if phase == "Failed" {
			logs, _ := terrak8s.RunKubectlAndGetOutputE(t, ns, "logs", pod)
			return "", retry.FatalError{Underlying: fmt.Errorf("%s failed: %s", pod, logs)}
		}
		if phase != "Succeeded" {
			return "", fmt.Errorf("phase=%q", phase)
		}
		return phase, nil
	})
	require.NoError(t, err)
	logs, err := terrak8s.RunKubectlAndGetOutputE(t, ns, "logs", pod)
	require.NoError(t, err)
	return strings.TrimSpace(logs)
}

// waitDBSystemField waits for a field of the DB system to reach want. When it does not, it logs
// what the function asked for and what the provider reported, so a failure shows whether the
// change reached OCI.
func waitDBSystemField(t *testing.T, ns *terrak8s.KubectlOptions, db, fieldPath, want string, retries int) {
	t.Helper()
	_, err := retry.DoWithRetryE(t, fmt.Sprintf("%s/%s %s==%s", OCIDBSystemKind, db, fieldPath, want), retries, 10*time.Second,
		func() (string, error) {
			got, err := terrak8s.RunKubectlAndGetOutputE(t, ns, "get", OCIDBSystemKind, db, "-o", fmt.Sprintf("jsonpath={%s}", fieldPath))
			if err != nil {
				return "", err
			}
			if got != want {
				return "", fmt.Errorf("got %q, want %q", got, want)
			}
			return got, nil
		})
	if err != nil {
		for _, f := range []string{".spec.forProvider.managementPolicy", ".status.atProvider.managementPolicy",
			`.status.conditions[?(@.type=="Synced")]`, `.status.conditions[?(@.type=="LastAsyncOperation")]`} {
			v, _ := terrak8s.RunKubectlAndGetOutputE(t, ns, "get", OCIDBSystemKind, db, "-o", fmt.Sprintf("jsonpath={%s}", f))
			t.Logf("%s/%s %s: %s", OCIDBSystemKind, db, f, v)
		}
	}
	require.NoError(t, err, "%s/%s: field %s never reached %q", OCIDBSystemKind, db, fieldPath, want)
}

// firstSecret returns the first Secret whose name starts with prefix, as secret/<name>.
func firstSecret(t *testing.T, ns *terrak8s.KubectlOptions, prefix string) string {
	t.Helper()
	secrets, err := terrak8s.RunKubectlAndGetOutputE(t, ns, "get", "secret", "-o", "name")
	require.NoError(t, err)
	for _, s := range strings.Fields(secrets) {
		if strings.HasPrefix(s, "secret/"+prefix) {
			return s
		}
	}
	t.Fatalf("no Secret named %s*", prefix)
	return ""
}

// testPostgreSQLClusterConnect runs the psql client pod once and requires its query to succeed.
func testPostgreSQLClusterConnect(t *testing.T, cluster, ns *terrak8s.KubectlOptions) {
	t.Helper()
	require.NoError(t, postgreSQLClusterConnectE(t, cluster, ns))
}

// postgreSQLClusterConnectE runs the psql client pod once and returns why its query failed, if it did.
func postgreSQLClusterConnectE(t *testing.T, cluster, ns *terrak8s.KubectlOptions) error {
	t.Helper()
	_, _ = terrak8s.RunKubectlAndGetOutputE(t, ns, "delete", "pod", PostgreSQLClusterClient, "--ignore-not-found", "--wait=true")
	applyFile(t, cluster, "./templates/postgresqlcluster_oci_client.yaml")
	_, err := retry.DoWithRetryE(t, "psql client succeeds", 30, 10*time.Second, func() (string, error) {
		phase, err := terrak8s.RunKubectlAndGetOutputE(t, ns, "get", "pod", PostgreSQLClusterClient, "-o", "jsonpath={.status.phase}")
		if err != nil {
			return "", err
		}
		if phase == "Failed" {
			logs, _ := terrak8s.RunKubectlAndGetOutputE(t, ns, "logs", PostgreSQLClusterClient)
			return "", retry.FatalError{Underlying: fmt.Errorf("client failed: %s", logs)}
		}
		if phase != "Succeeded" {
			return "", fmt.Errorf("phase=%q", phase)
		}
		return phase, nil
	})
	return err
}

// testPostgreSQLClusterRefusals checks that the first iteration refuses fields it does not
// implement and requires the values a cluster without a class sets, each named in the message.
func testPostgreSQLClusterRefusals(t *testing.T, ns *terrak8s.KubectlOptions) {
	cases := map[string]struct{ spec, want string }{
		"className":      {`{"className":"standard","version":"17","storage":{"sizeGB":50}}`, "className is not available yet"},
		"parameters":     {`{"parameters":{"work_mem":"64MB"},"version":"17","storage":{"sizeGB":50}}`, "parameters is not available yet"},
		"version":        {`{"storage":{"sizeGB":50}}`, "version is required"},
		"storage.sizeGB": {`{"version":"17"}`, "storage.sizeGB is required"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			manifest := fmt.Sprintf(`{"apiVersion":"database.entigo.com/v1alpha2","kind":"PostgreSQLCluster",`+
				`"metadata":{"name":"pgc-refused","namespace":"%s"},"spec":%s}`, PostgreSQLClusterNamespace, tc.spec)
			out, err := terrak8s.RunKubectlAndGetOutputE(t, ns, "create", "--dry-run=server", "-f", writeTemp(t, manifest))
			require.Error(t, err, "the cluster must be refused")
			require.Contains(t, out, tc.want)
		})
	}
}

func writeTemp(t *testing.T, content string) string {
	t.Helper()
	f := t.TempDir() + "/manifest.json"
	require.NoError(t, os.WriteFile(f, []byte(content), 0o600))
	return f
}

func cleanupPostgreSQLClusterOCI(t *testing.T, cluster, ns *terrak8s.KubectlOptions) {
	cleanupDeleteAndWait(t, ns, PostgreSQLClusterKind, PostgreSQLClusterObserved, 30)
	_, _ = terrak8s.RunKubectlAndGetOutputE(t, ns, "delete", "pod", PostgreSQLClusterClient, PostgreSQLClusterUserClient,
		PostgreSQLClusterCheck, "--ignore-not-found")
	// The cluster's users and databases block its deletion, so they go first.
	remote := terrak8s.NewKubectlOptions(cluster.ContextName, cluster.ConfigPath, PostgreSQLClusterRemoteNamespace)
	cleanupDeleteAndWait(t, ns, PostgresqlDatabaseKind, PostgreSQLClusterDatabase, 30)
	cleanupDeleteAndWait(t, ns, PostgresqlUserKind, PostgreSQLClusterUser, 30)
	cleanupDeleteAndWait(t, remote, PostgresqlUserKind, PostgreSQLClusterRemoteUser, 30)
	_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", "namespace", PostgreSQLClusterRemoteNamespace, "--ignore-not-found")
	// Deletion protection is the default, so it is switched off before the cluster is deleted.
	_, _ = terrak8s.RunKubectlAndGetOutputE(t, ns, "patch", PostgreSQLClusterKind, PostgreSQLClusterName,
		"--type=merge", "-p", `{"spec":{"deletionProtection":false}}`)
	cleanupDeleteAndWait(t, ns, PostgreSQLClusterKind, PostgreSQLClusterName, 90)
	_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", "namespace", PostgreSQLClusterNamespace, "--ignore-not-found")
}
