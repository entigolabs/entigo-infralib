## Opinionated helm package for crossplane ##

This module depends on: modules/k8s/crossplane-core

This will initialize the [provider-gcp](https://github.com/crossplane-contrib/provider-gcp).

The Helm package is made up of 2 ArgoCD sync waves.

### Observers ###

`global.createNamespacedObservers: true` creates observe-only resources (`managementPolicies: ["Observe"]`) in the
module's namespace for the platform-apis functions to read: the GKE cluster as `Cluster` `gke`, and its `main` node
pool as `NodePool` `template`. They are filled from the `google/gke` outputs (`agent_input_google.yaml`), and the
providers in `global.observerProviders` are installed with them. An observer reads the resource and never changes or
deletes it.



### Example code ###

```
    modules:
      - name: crossplane-google
        source: crossplane-google

```

