## Opinionated helm package for grafana ##

In addition to installing grafana with Helm it also created the needed IRSA with crossplane.



### Dashboards ###

The dashboards are files of this module, `dashboards/<folder>/*.json`. Nothing is downloaded from grafana.com
when grafana starts. `templates/dashboards.yaml` turns each file into a ConfigMap that the dashboard sidecar
loads: `kubernetes/` into the folder Kubernetes, `loki/` into Loki, and `aws/` into Kubernetes on AWS only.
A ConfigMap of your own with the label `grafana_dashboard` in the namespace of grafana is loaded the same way,
its `grafana_folder` annotation names the folder.

To update a dashboard replace its file. To add one put the file in the folder, add a row here and add its
author and licence to `THIRD-PARTY-LICENSE.txt`.

| File | Source | Changes |
|------|--------|---------|
| `kubernetes/global.json` | grafana.com 15757 revision 43 | |
| `kubernetes/namespaces.json` | grafana.com 15758 revision 46 | |
| `kubernetes/nodes.json` | grafana.com 15759 revision 40 | |
| `kubernetes/pods.json` | grafana.com 15760 revision 39 | |
| `kubernetes/apiserver.json` | grafana.com 15761 revision 21 | |
| `kubernetes/limitsrequests.json` | grafana.com 22849 revision 9 | |
| `kubernetes/crossplane.json` | grafana.com 24549 revision 3 | |
| `kubernetes/pvc.json` | grafana.com 13646 revision 2 | The import-time input `DS_PROMETHEUS` points at the datasource variable. |
| `kubernetes/trivy-operator-vulnerabilities.json` | grafana.com 16337 revision 16 | |
| `kubernetes/karpenter.json` | grafana.com 22171 revision 8 | |
| `kubernetes/cluster-autoscaler.json` | grafana.com 22174 revision 5 | |
| `kubernetes/external-dns.json` | grafana.com 23969 revision 1 | CPU usage read from the container metric instead of a recording rule that the clusters do not have. |
| `kubernetes/external-secrets.json` | grafana.com 21640 revision 4 | Job filter replaced (every annotated pod shares one job, so it selected the controllers of every operator in the cluster), rows collapsed. |
| `kubernetes/kyverno.json` | kyverno chart 3.8.2 | Without the rows for ClusterPolicy metrics, which the policy kinds of the modules do not emit. |
| `kubernetes/cert-manager.json` | grafana.com 20842 revision 3 | Cluster variable has All, which also matches metrics without a cluster label. |
| `kubernetes/alloy-controller.json`, `alloy-resources.json`, `alloy-prometheus-remote-write.json`, `alloy-loki.json` | alloy-mixin of grafana/alloy v1.23.0, `operations/alloy-mixin/rendered/dashboards` | Cluster and namespace variables have All, which also matches metrics without those labels. |
| `kubernetes/tempo-reads.json`, `tempo-writes.json` | tempo-mixin of grafana/tempo v3.1.2, `operations/tempo-mixin-compiled/dashboards` | The per-microservice job and container filters select the namespace instead, the module runs the single binary. Cluster variable has All. The memcached, gateway and Kafka panels stay empty. |
| `kubernetes/kiali.json` | written for this module | Kiali's own metrics, there is no published dashboard for them. |
| `aws/aws-alb.json` | grafana.com 18319 revision 2 | Job filter replaced by an instance variable that selects the AWS Load Balancer Controller pods. |
| `loki/log-search.json` | written for this module | |

### Azure ###

Azure Monitor datasource (metrics, Log Analytics, Resource Graph) with workload identity: a WorkloadIdentity
(crossplane-azure) gives grafana Monitoring Reader on the agent resource group and the AKS node resource group.

### Example code ###

```
    modules:
      - name: grafana
        source: grafana

```
