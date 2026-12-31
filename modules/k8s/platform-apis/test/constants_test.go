package test

import "time"

const (
	// ── ArgoCD sync / health timing ──────────────────────────────────────────

	syncMaxAttempts       = 5
	syncRetryInitialDelay = 10 * time.Second
	syncRetryDelay        = 30 * time.Second
	syncPollRetries       = 60
	syncPollInterval      = 10 * time.Second
	healthRetries         = 30
	healthInterval        = 10 * time.Second

	// ── Crossplane package kinds ──────────────────────────────────────────────

	FunctionKind      = "function.pkg.crossplane.io"
	ConfigurationKind = "configuration.pkg.crossplane.io"

	// ── Configuration names ───────────────────────────────────────────────────

	CronjobConfigurationName           = "platform-apis-cronjob"
	KafkaConfigurationName             = "platform-apis-kafka"
	MariadbConfigurationName           = "platform-apis-mariadb"
	PostgresqlConfigurationName        = "platform-apis-postgresql"
	PostgreSQLClusterConfigurationName = "platform-apis-postgresqlcluster"
	RabbitMQConfigurationName          = "platform-apis-rabbitmq"
	RepositoryConfigurationName        = "platform-apis-repository"
	S3BucketConfigurationName          = "platform-apis-s3bucket"
	ValkeyConfigurationName            = "platform-apis-valkey"
	WebaccessConfigurationName         = "platform-apis-webaccess"
	WebappConfigurationName            = "platform-apis-webapp"
	ZoneConfigurationName              = "platform-apis-zone"

	// ── Function names ────────────────────────────────────────────────────────

	ArtifactFunctionName   = "platform-apis-artifact-fn"
	DatabaseFunctionName   = "platform-apis-database-fn"
	NetwokringFunctionName = "platform-apis-networking-fn"
	StorageFunctionName    = "platform-apis-storage-fn"
	TenancyFunctionName    = "platform-apis-tenancy-fn"
	WorkloadFunctionName   = "platform-apis-workload-fn"
	QueueFunctionName      = "platform-apis-queue-fn"
	MqFunctionName         = "platform-apis-mq-fn"

	// ── Zone Kyverno ─────────────────────────────────────────────────────

	ContributorKeyIDEnv  = "CONTRIBUTOR_AWS_ACCESS_KEY_ID"
	ContributorSecretEnv = "CONTRIBUTOR_AWS_SECRET_ACCESS_KEY"
	MaintainerKeyIDEnv   = "MAINTAINER_AWS_ACCESS_KEY_ID"
	MaintainerSecretEnv  = "MAINTAINER_AWS_SECRET_ACCESS_KEY"

	KyvernoTestNSName         = "kyverno-test"
	KyvernoTestTmpNSName      = "kyverno-test-tmp"
	KyvernoTestRepositoryName = "kyverno-test-repo"

	// The heartbeat behind the namespace metadata sweep, and the refreshInterval the test
	// environments set it to in test/tests/config. The shipped default is far longer.
	MetadataSyncEntryName    = "platform-apis-namespace-metadata-sync"
	MetadataSyncTestInterval = "1m"

	// ── Zone ─────────────────────────────────────────────────────────────────

	ZoneApplicationName    = "app-of-zones"
	ZoneKind               = "zone.tenancy.entigo.com"
	NodeGroupKind          = "nodegroup.eks.aws.upbound.io"
	ZoneAName              = "a"
	ZoneBName              = "b"
	ZoneAPool              = "default"
	ZoneBPool              = "default-a"
	ZoneBPoolNamespace     = "b1"
	AAppsApplicationName   = "a-apps"
	BAppsApplicationName   = "b-apps"
	BDeniedApplicationName = "b-denied"
	AuthzTestUser          = "oidc:e2e-zone-authz"
	GroupRoleTestUser      = "e2e-zone-role"
	ArgoCDRBACConfig       = "argocd-rbac-cm"
	AppProjectKind         = "appprojects.argoproj.io"
	RoleGrantKind          = "rolegrants.authz.entigo.com"

	// ── Zone secret store ────────────────────────────────────────────────────

	ClusterSecretStoreKind     = "clustersecretstore.external-secrets.io"
	PushSecretKind             = "pushsecret.external-secrets.io"
	ZoneSecretStoreA           = "zone-a"
	DatabaseEnvironmentConfig  = "platform-apis-database"
	SecretStoreRemoteKeyPrefix = "platform-apis-test-zss-"
	SecretStorePushA           = "zss-push-a"
	SecretStorePushB           = "zss-push-b"
	SecretStorePushUntagged    = "zss-push-untagged"
	SecretStoreValue           = "zone-secret-store-test"
	SecretStoreSourceName      = "zss-source"
	SecretStoreLegacyESName    = "zss-legacy"
	SecretStoreZoneESName      = "zss-zone"
	SecretStoreUntaggedESName  = "zss-zone-untagged"
	SecretStoreOtherZoneESName = "zss-zone-other-zone"
	SecretStoreForeignESName   = "zss-foreign-namespace"
	SecretStoreSwitchESName    = "zss-switch"

	OCINodePoolKind  = "nodepool.containerengine.oci.upbound.io"
	OCIZoneName      = "oci"
	OCIZonePool      = "default"
	OCIZoneNamespace = "oci1"
	OCIZonePodName   = "oci1-pause"
	OCIZoneTemplate  = "./templates/oci_zone.yaml"
	OCIZoneMemoryGB  = 8
	// the rollout test switches between the two
	OCIZoneRolloutMemoryGB = 12

	AzureNodePoolKind      = "kubernetesclusternodepools.containerservice.azure.m.upbound.io"
	AzureProviderNamespace = "crossplane-azure"
	AzureZoneName          = "azure"
	AzureZonePool          = "default"
	AzureZoneNamespace     = "azure1"
	AzureZonePodName       = "azure1-pause"
	AzureZoneTemplate      = "./templates/azure_zone.yaml"
	AzureZoneVMSize        = "Standard_D2s_v6"
	// the rollout test switches between the two
	AzureZoneRolloutVMSize = "Standard_D4s_v6"
	// an app in the Zone namespace, reached through each gateway of azure_biz from a client Pod
	AzureZoneAppTemplate   = "./templates/azure_zone_app.yaml"
	AzureZoneClientPodName = "azure1-client"
	AzureZoneEchoPodName   = "azure1-echo"
	AzureGatewayNamespace  = "azure-gateway"

	GoogleNodePoolKind           = "nodepools.container.gcp.m.upbound.io"
	GoogleProviderNamespace      = "crossplane-google"
	GoogleZoneName               = "google"
	GoogleZonePool               = "default"
	GoogleZoneNamespace          = "google1"
	GoogleZonePodName            = "google1-pause"
	GoogleZoneTemplate           = "./templates/google_zone.yaml"
	GoogleZoneMachineType        = "e2-standard-2"
	GoogleZoneRolloutMachineType = "n2-standard-2"
	GoogleZoneAppTemplate        = "./templates/google_zone_app.yaml"
	GoogleZoneClientPodName      = "google1-client"
	GoogleZoneEchoPodName        = "google1-echo"
	GoogleGatewayNamespace       = "google-gateway"

	// ── Zone rollout ─────────────────────────────────────────────────────────

	zoneLabelKey               = "tenancy.entigo.com/zone"
	zonePoolKey                = "tenancy.entigo.com/zone-pool"
	ZoneRolloutName            = "rollout"
	ZoneRolloutTemplate        = "./templates/zone_rollout.yaml"
	ZoneRolloutInstanceType    = "t3.medium"
	ZoneRolloutNewInstanceType = "t3.large"
	rolloutPollInterval        = 15 * time.Second
	// 20 minutes for creating the node pools and their nodes
	rolloutSetupRetries = 80
	// 40 minutes for replacing the nodes of both pools one after another
	rolloutRetries        = 160
	rolloutCleanupRetries = 120
	// The waits end this long before the go test timeout, whose panic loses the failure details.
	rolloutDeadlineMargin = 3 * time.Minute
	// A node of a finished rollout can stay Ready while cordoned until Kubernetes notices its
	// instance is gone, ~40-50s.
	rolloutDrainGrace = 2 * time.Minute

	// ── PostgreSQLCluster on OCI ─────────────────────────────────────────────

	// The suite's Zone of its own, so the OCI Zone's rollout never drains its client pods.
	PostgreSQLClusterZoneName       = "oci-pg"
	PostgreSQLClusterKind           = "postgresqlclusters.database.entigo.com"
	PostgreSQLClusterNamespace      = "test-postgresqlcluster"
	PostgreSQLClusterName           = "pgc-oci"
	PostgreSQLClusterSecret         = "pgc-oci-dbadmin"
	PostgreSQLClusterObserved       = "pgc-oci-observed"
	PostgreSQLClusterObservedSecret = "pgc-oci-observed-dbadmin"
	PostgreSQLClusterClient         = "pgc-oci-client"

	PostgreSQLClusterUser       = "app"
	PostgreSQLClusterUserSecret = "pgc-oci-app"
	PostgreSQLClusterUserClient = "pgc-oci-user-client"
	PostgreSQLClusterDatabase   = "appdb"
	PostgreSQLClusterCheck      = "pgc-oci-contents-check"
	// A user in another namespace of the Zone, with a Secret name of its own.
	PostgreSQLClusterRemoteNamespace = "test-postgresqlcluster-remote"
	PostgreSQLClusterRemoteUser      = "remote"
	PostgreSQLClusterRemoteSecret    = "remote-login"
	OCIDBSystemKind                  = "psqldbsystems.psql.oci.m.upbound.io"
	PostgreSQLOCIConfigKind          = "postgresqlociconfigs.oci.database.entigo.com"

	// ── CronJob ───────────────────────────────────────────────────────────────

	CronjobNamespaceName   = "test-cronjob"
	CronjobApplicationName = "test-cronjob"
	CronjobName            = "test-cronjob"
	CronjobKind            = "cronjobs.workload.entigo.com"
	BatchCronjobKind       = "cronjob"
	CronjobInitialSchedule = "0 * * * *"
	CronjobUpdatedSchedule = "30 * * * *"

	// ── Kafka ─────────────────────────────────────────────────────────────────

	KafkaNamespaceName          = "test-kafka"
	KafkaClusterNamespaceName   = "crossplane-kafka-biz"
	KafkaClusterApplicationName = "test-kafka-cluster"

	KafkaClusterName              = "test-kafka-cluster"
	KafkaMSKObserverName          = KafkaClusterName + "-observed"
	KafkaMSKKind                  = "msks.queue.entigo.com"
	KafkaMSKClusterKind           = "serverlesscluster.kafka.aws.upbound.io"
	KafkaSecurityGroupName        = KafkaClusterName + "-sg"
	KafkaSecurityGroupIngressName = KafkaClusterName + "-sg-ingress"
	KafkaClusterProvCfgKind       = "clusterproviderconfig.kafka.m.crossplane.io"

	KafkaTopicName              = "test-topic-a"
	KafkaTopicKind              = "topics.queue.entigo.com"
	KafkaProvTopicKind          = "topic.topic.kafka.m.crossplane.io"
	KafkaTopicPartitions        = "6"
	KafkaTopicUpdatedPartitions = "9"
	KafkaTopicReplicationFactor = "3"

	// ── PostgreSQL ────────────────────────────────────────────────────────────

	PostgresqlNamespaceName   = "test-postgresql"
	PostgresqlApplicationName = "test-postgresql"

	PostgresqlInstanceName = "postgresql-instance-test"
	PostgresqlInstanceKind = "pginstances.database.entigo.com"
	RdsInstanceKind        = "instance.rds.aws.m.upbound.io"
	SecurityGroupKind      = "securitygroup.ec2.aws.m.upbound.io"
	SecurityGroupRuleKind  = "securitygrouprule.ec2.aws.m.upbound.io"
	ExternalSecretKind     = "externalsecret.external-secrets.io"
	SqlProviderConfigKind  = "providerconfig.postgresql.sql.m.crossplane.io"

	PostgresqlLifecycleName = "postgresql-instance-lifecycle"
	RdsParameterGroupKind   = "parametergroup.rds.aws.m.upbound.io"

	// PostgresqlAvailabilityZoneName is a standalone instance with nothing composed on top of it,
	// so its slow multiAZ conversions run in parallel with the rest of the suite.
	PostgresqlAvailabilityZoneName = "postgresql-instance-az"

	PostgresqlAdminUserName     = "test-owner"
	PostgresqlUserKind          = "postgresqlusers.database.entigo.com"
	PostgresqlAdminUserSpecName = "test_owner"
	PostgresqlRegularUserName   = "test-user"
	SqlRoleKind                 = "role.postgresql.sql.m.crossplane.io"

	RegularUserExpectedGrantName  = "grant-" + PostgresqlRegularUserName + "-test-owner-" + PostgresqlInstanceName
	RegularUserExpectedUsageName  = "usage-" + RegularUserExpectedGrantName
	RegularUserExpectedSecretName = PostgresqlInstanceName + "-" + PostgresqlRegularUserName

	AdminUserInstanceProtectionName   = "user-" + PostgresqlAdminUserName + "-instance-protection"
	RegularUserInstanceProtectionName = "user-" + PostgresqlRegularUserName + "-instance-protection"

	PostgresqlDatabaseKind = "postgresqldatabases.database.entigo.com"
	SqlDatabaseKind        = "database.postgresql.sql.m.crossplane.io"
	SqlExtensionKind       = "extension.postgresql.sql.m.crossplane.io"
	SqlGrantKind           = "grant.postgresql.sql.m.crossplane.io"
	UsageKind              = "usage.protection.crossplane.io"

	DatabaseOneName     = "database-one-test"
	DatabaseOneSpecName = "database_one_test"
	DatabaseTwoName     = "database-two-test"
	MinimalDatabaseName = "database-minimal-test"

	DatabaseGrantExpectedName    = DatabaseOneName + "-grant-owner-to-dbadmin"
	DatabaseTwoGrantExpectedName = DatabaseTwoName + "-grant-owner-to-dbadmin"

	DatabaseOneOwnerProtectionName     = DatabaseOneName + "-owner-protection"
	DatabaseTwoOwnerProtectionName     = DatabaseTwoName + "-owner-protection"
	MinimalDatabaseOwnerProtectionName = MinimalDatabaseName + "-owner-protection"

	DatabaseOneInstanceProtectionName     = "database-" + DatabaseOneName + "-instance-protection"
	DatabaseTwoInstanceProtectionName     = "database-" + DatabaseTwoName + "-instance-protection"
	MinimalDatabaseInstanceProtectionName = "database-" + MinimalDatabaseName + "-instance-protection"

	// ── Repository ────────────────────────────────────────────────────────────

	RepositoryNamespaceName   = "test-repository"
	RepositoryApplicationName = "test-repository"

	RepositoryMinimalName       = "test-repo"
	RepositoryNamedName         = "test-repo-named"
	RepositoryNamedECRName      = "test-ecr-name"
	RepositoryNamedPath         = "test/path"
	RepositoryNamedExternalName = RepositoryNamedPath + "/" + RepositoryNamedECRName

	RepositoryLifecycleName = "test-repo-lifecycle"

	RepositoryKind         = "repositories.artifact.entigo.com"
	ECRRepositoryKind      = "repository.ecr.aws.m.upbound.io"
	ECRLifecyclePolicyKind = "lifecyclepolicy.ecr.aws.m.upbound.io"

	// ── S3 Bucket ─────────────────────────────────────────────────────────────

	S3BucketNamespaceName   = "test-s3bucket"
	S3BucketApplicationName = "test-s3bucket"

	S3MinimalName = "test-s3-minimal"

	S3BucketKind               = "s3buckets.storage.entigo.com"
	S3BucketAwsKind            = "bucket.s3.aws.m.upbound.io"
	S3IAMUserKind              = "user.iam.aws.m.upbound.io"
	S3IAMRoleKind              = "role.iam.aws.m.upbound.io"
	S3IAMPolicyKind            = "policy.iam.aws.m.upbound.io"
	S3SecretsManagerSecretKind = "secret.secretsmanager.aws.m.upbound.io"

	// ── Valkey ────────────────────────────────────────────────────────────────

	ValkeyNamespaceName   = "test-valkey"
	ValkeyApplicationName = "test-valkey"
	ValkeyLifecycleName   = "test-valkey-lifecycle"
	ValkeyParametersName  = "test-valkey-parameters"

	ValkeyInstanceKind         = "valkeyinstances.database.entigo.com"
	ValkeyReplicationGroupKind = "replicationgroup.elasticache.aws.m.upbound.io"
	ValkeyParameterGroupKind   = "parametergroup.elasticache.aws.m.upbound.io"

	// ── RabbitMQ ──────────────────────────────────────────────────────────────

	RabbitMQNamespaceName   = "test-rabbitmq"
	RabbitMQApplicationName = "test-rabbitmq"

	RabbitMQBrokerName    = "test-rabbitmq-broker"
	RabbitMQBrokerKind    = "rabbitmqbrokers.mq.entigo.com"
	RabbitMQAwsBrokerKind = "broker.mq.aws.m.upbound.io"
	RabbitMQAwsConfigKind = "configuration.mq.aws.m.upbound.io"

	// Config lifecycle: broker starts on 3.13 (chart) and is upgraded to 4.2; both run on mq.m7g.
	RabbitMQStartVersion   = "3.13"
	RabbitMQUpgradeVersion = "4.2"

	RabbitMQConnectionSecretName  = RabbitMQBrokerName + "-connection"
	RabbitMQCredentialsSecretName = RabbitMQBrokerName + "-credentials"

	// Second broker, created publiclyAccessible: composes no security group at all.
	RabbitMQPublicBrokerName            = "test-rabbitmq-public-broker"
	RabbitMQPublicConnectionSecretName  = RabbitMQPublicBrokerName + "-connection"
	RabbitMQPublicCredentialsSecretName = RabbitMQPublicBrokerName + "-credentials"

	// ── MariaDB ───────────────────────────────────────────────────────────────

	MariadbNamespaceName   = "test-mariadb"
	MariadbApplicationName = "test-mariadb"

	MariadbInstanceName          = "mariadb-instance-test"
	MariadbInstanceKind          = "mariadbinstances.database.entigo.com"
	MariadbSqlProviderConfigKind = "providerconfig.mysql.sql.m.crossplane.io"

	MariadbLifecycleName = "mariadb-instance-lifecycle"

	MariadbUserKind         = "mariadbusers.database.entigo.com"
	MariadbDatabaseKind     = "mariadbdatabases.database.entigo.com"
	MysqlUserKind           = "user.mysql.sql.m.crossplane.io"
	MysqlGrantKind          = "grant.mysql.sql.m.crossplane.io"
	MysqlDatabaseKind       = "database.mysql.sql.m.crossplane.io"
	MariadbUserName         = "test-user"
	MariadbUserSpecName     = "test_user"
	MariadbUserGrantUser    = "test-user"
	MariadbUserDatabaseName = "test-user-db"
	MariadbDatabaseSpecName = "test_user_db"

	MariadbUserExpectedGrantName  = "grant-" + MariadbUserName + "-" + MariadbUserGrantUser + "-" + MariadbInstanceName
	MariadbUserExpectedUsageName  = "usage-grant-" + MariadbUserName + "-" + MariadbUserGrantUser + "-" + MariadbInstanceName
	MariadbUserExpectedSecretName = MariadbInstanceName + "-" + MariadbUserName

	MariadbUserDbProtectionName           = "db-protection-" + MariadbUserName + "-" + MariadbUserGrantUser + "-" + MariadbInstanceName
	MariadbUserInstanceProtectionName     = "user-" + MariadbUserName + "-instance-protection"
	MariadbDatabaseInstanceProtectionName = "database-" + MariadbUserDatabaseName + "-instance-protection"

	// ── WebApp ────────────────────────────────────────────────────────────────

	WebAppNamespaceName   = "test-webapp"
	WebAppApplicationName = "test-webapp"

	WebAppName           = "test-webapp"
	WebAppDeploymentName = "test-webapp"
	WebAppServiceName    = "test-webapp-service"
	WebAppSecretName     = "test-webapp-nginx-secret"

	WebAppKind = "webapps.workload.entigo.com"

	// ── WebAccess ─────────────────────────────────────────────────────────────

	WebAccessNamespaceName   = "test-webaccess"
	WebAccessApplicationName = "test-webaccess"

	WebAccessName = "test-webaccess"

	WebAccessKind             = "webaccesses.networking.entigo.com"
	WebAccessVirtualSvcKind   = "virtualservices.networking.istio.io"
	WebAccessServiceEntryKind = "serviceentries.networking.istio.io"
	WebAccessDestRuleKind     = "destinationrules.networking.istio.io"
)

// Pools of the Zones the rollout tests change together.
var (
	ZoneRolloutPools = []string{"first", "second"}
	OCIZonePools     = []string{OCIZonePool, "second"}
	AzureZonePools   = []string{AzureZonePool, "second"}
	GoogleZonePools  = []string{GoogleZonePool, "second"}
)

// cloud names the cloud a test environment runs on, as the platform-apis chart's global.cloudProvider does.
type cloud string

const (
	cloudAWS    cloud = "aws"
	cloudAzure  cloud = "azure"
	cloudOracle cloud = "oracle"
)
