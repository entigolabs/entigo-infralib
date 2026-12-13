# extra-ca

Lets the pods of the listed namespaces trust private CA certificates, for example the CA that signs the
gateway certificates of a platform without public certificates.

The certificates are kept in a ConfigMap in the module's namespace. Two Kyverno policies copy it into every
listed namespace and mount it into every pod created there, each certificate as the file `/etc/ssl/certs/<its name>`
(`company-root.crt` below). `mountPath` sets another directory. Needs the `kyverno` module.

```yaml
    modules:
      - name: extra-ca
        source: extra-ca
        inputs:
          certificates:
            company-root.crt: |
              -----BEGIN CERTIFICATE-----
              ...
              -----END CERTIFICATE-----
          namespaces:
            - argocd
            - grafana
```

- A pod gets the certificates when it is created. Deployments, StatefulSets and DaemonSets in the listed
  namespaces are therefore restarted when the module is installed and when the certificates change: Kyverno sets
  a checksum on their pod template, and its background controller gets the right to update these three kinds.
  A pod that belongs to none of the three (a Job's pod, a pod created directly) is not restarted: do that by hand.
  `restartWorkloads: false` turns this off.
- Go programs trust them: Go reads every file in `/etc/ssl/certs`. Other programs don't. OpenSSL (curl, Python, Ruby)
  reads only the image's bundle and hash named files there, and Java, Node.js and Python `certifi` have bundles of
  their own: point them at a mounted file with their own setting (`SSL_CERT_FILE`, `curl --cacert`,
  `REQUESTS_CA_BUNDLE`, `NODE_EXTRA_CA_CERTS`, a Java truststore). Some of these replace the program's own list
  instead of adding to it (e.g. `curl --cacert` in the curl image): check that public certificates still work, or
  use a file that has both.
- The name of a certificate is its file name: letters, digits, `-`, `_` and `.`. A name an image uses for its own
  bundle (`ca-certificates`, `ca-bundle`) would replace that bundle.
- A container that already has a volume mounted at the directory is left alone: the files can't be mounted into it.
- While Kyverno is unavailable no pod can be created in the listed namespaces, so that none starts without the
  certificates.
- Kyverno skips `kube-system`, `kube-public`, `kube-node-lease` and its own namespace: listing them does nothing.
- Removing a namespace from the list deletes its copy of the ConfigMap, unless the certificates change in the same
  update: the copy then stays and is no longer updated, delete it by hand. Pods already running keep the
  certificates, new ones start without them.
- Without `certificates` or without `namespaces` the module installs nothing.
