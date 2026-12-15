# TeaChart

TeaChart is a tool for managing docker containers like Helm Chart.
As usual, we use [docker compose](https://github.com/docker/compose) to manage our docker containers.
But for some big systems which have lots of containers, we devote our energy in maintaining config files.
Then TeaChart can help to do this.
TeaChart uses [Helm Chart](https://github.com/helm/helm)'s render engine to generate config files automatically.
This project is WIP. May have breaking changes in the future.

## Install

As project is WIP, so binary releases will not be provided now.
We recommend you using [Dev Container](https://code.visualstudio.com/docs/devcontainers/containers), then there's no need to prepare the build enviroment.

Then run the command below in terminal to build the binary.

``` bash
make build
```

At last, you can add the binary `teachart` to your `PATH`, then you are ready to go.

## Usage

### For user

First, you need to add a repository. All repositories are managed by `go-git`.
They will be all saved in `repos` folder under the binary install folder.

``` bash
# add teachart repository, NAME will be the folder name. 
# So disallowed charactors in folder name, can not be used here
teachart repo add REPO_NAME https://github.com/xxx/xxx
# if the repo folder already exists, you can add --force/-f flag to overwirte it.
teachart repo add REPO_NAME https://github.com/xxx/xxx -f
```

Then you can install the added chart repo.
But before do that, you should notice that there are many changeable values in a chart.
All of them have default values. For most of the time, the default values should be overwirted.
For example, the database username and password. So if necessary, you can edit your own `values.yaml`.
And pass it by using `--values/-f` flag as following.

``` bash
teachart install REPO_NAME -f PATH_TO_VALUES_YAML
```

Sometimes, chart may not provide changeable values.
You can use `--set` flag to change the docker compose config file, what ever you want.

``` bash
teachart install REPO_NAME --set xxx.xxx.xxx=xxx
```

After the installation, teachart will generate docker compose yaml files in `.teachart` under the work directory.
Ensure not deleting `.teachart` folder, as it will be used when uninstall the chart.
You can uninstall the chart by the following command.

``` bash
teachart uninstall
```

You can use `-h` flag to check more optional flags which are not mentioned here.

### Use standard Helm charts

Besides TeaChart's own charts, `teachart` can use standard Helm charts.
The chart is rendered with Helm's engine (the result is the same as `helm template`),
then the Kubernetes resources are converted to a docker compose project.
No `helm` binary and no Kubernetes cluster is needed, only Docker.

#### Chart type

If `Chart.yaml` has an `apiVersion` field, the chart is a standard Helm chart.
Otherwise it is a TeaChart chart, which works as described above.
`install`, `template` and `convert` accept `--chart-type auto|helm|teachart` (default `auto`) to force the type.
Forcing the wrong type fails with an error saying the chart type may be wrong.

#### Chart sources

``` bash
# local directory or .tgz file
teachart convert ./mychart
teachart convert ./mychart-0.1.0.tgz
# Helm repository, --version is a version constraint (latest by default)
teachart convert --repo https://stefanprodan.github.io/podinfo podinfo --version 6.5.0
# OCI registry
teachart convert oci://ghcr.io/stefanprodan/charts/podinfo --version 6.5.0
# git repository added by `teachart repo add` (existing behaviour)
teachart install REPO_NAME
```

- If the argument is an existing local path, it is always used as a path.
  To use a git repository with the same name, write the bare name without `./`
  and make sure there is no directory with that name in the current directory.
- `--repo` and an `oci://` address are mutually exclusive.
- `--username` and `--password` are used for both Helm repositories and OCI registries.
  For OCI, credentials saved by `helm registry login` or `docker login` are used too.
- Subchart dependencies are used from the `charts/` directory.
  Dependencies declared in `Chart.yaml` but not downloaded yet are fetched automatically,
  like `helm dependency build`. `condition` and `tags` work as in Helm.

#### Commands

``` bash
# write compose.yaml and files/ to ./demo-compose (or the directory given by -o)
teachart convert ./mychart -p demo
teachart convert ./mychart -p demo -o ./out --force
# print the compose YAML, or the rendered Kubernetes manifests
teachart template ./mychart -p demo
teachart template ./mychart -p demo --show-manifests
# run and remove the chart as a compose project
teachart install ./mychart -p demo --publish-all
teachart uninstall -p demo
# convert without starting containers, and report everything that is skipped
teachart lint ./mychart -p demo
```

- `convert` writes `compose.yaml` and the config/secret files it references (in `files/`, next to `compose.yaml`),
  so the directory can be copied anywhere and used with `docker compose up`.
  The default output directory is `./<release>-compose`.
  It fails if the directory exists and is not empty, unless `--force` is set.
  Warnings are written to stderr. The last line on stdout is the output directory.
- `-p/--project-name` is both the Helm release name and the compose project name.
  `--namespace` (default `default`) and `--kube-version` set `.Release.Namespace` and `.Capabilities.KubeVersion`.
- `--strict` makes any skipped resource or field fail with a non-zero exit code. Nothing is written or started.
- `--set`, `--set-string`, `--set-file`, `--set-json`, `--set-literal` and `-f` work as usual,
  and values are validated by `values.schema.json`.
- `install` writes the result to `.teachart` and runs `docker compose up`.
  `NOTES.txt` is printed after the installation. `uninstall` works the same as for TeaChart charts.
- The converted project is validated with compose's loader before it is written or started.

#### Port publishing

- `NodePort` and `LoadBalancer` services are published to the host.
  The host port is `nodePort` if set, otherwise `port`. The container port is `targetPort`.
- `ClusterIP` services are not published, unless `--publish-all` is set.
  Then they are published as `port:targetPort`.
- Headless services (`clusterIP: None`) only add network aliases.
- Every service adds the aliases `<svc>`, `<svc>.<namespace>`, `<svc>.<namespace>.svc` and
  `<svc>.<namespace>.svc.cluster.local` to the compose service of the workload it selects,
  so Kubernetes service addresses written in the chart can be resolved in the compose network.
- Aliases cannot change ports. If `port` differs from `targetPort`,
  other containers must connect to `targetPort`. A warning is printed for this case.
- If several services publish the same host port, a warning lists the conflicting ports.
  Whether it fails is decided by `docker compose up`.

#### Mapping

| Kubernetes resource / field | Compose result |
|---|---|
| Deployment, StatefulSet, ReplicaSet, Pod | One service per container. The service name is `<workload>`, or `<workload>-<container>` for several containers. `replicas` becomes `deploy.replicas` (a StatefulSet with several replicas starts only 1, with a warning) |
| DaemonSet | A service with 1 replica, with a warning |
| Job, `pre-install` / `post-install` hook Job | A service with `restart: "no"`. A `pre-install` Job becomes a `depends_on` of the other services with condition `service_completed_successfully` |
| CronJob | Skipped with a warning |
| initContainers | A separate service `<workload>-init-<container>`. The main container depends on it with condition `service_completed_successfully` |
| image, command/args, env (including `valueFrom` of ConfigMap/Secret and `envFrom`), workingDir, securityContext runAsUser/runAsGroup, privileged, capabilities | The matching compose fields. Values referenced by env are resolved during conversion and written in plain text |
| resources limits / requests | `deploy.resources.limits` / `reservations` |
| livenessProbe (exec) | `healthcheck`. `httpGet` and `tcpSocket` probes are skipped with a warning, because the image may not have curl or nc |
| Service | Network aliases on the selected workload, see "Port publishing" |
| Service ports | Published as described in "Port publishing" |
| ConfigMap mounted as volume | compose `configs`, one file per key, written under `files/` and mounted at the original path (with `subPath`, only that key is mounted) |
| Secret mounted as volume | compose `secrets`, decoded and written under `files/` with mode 0600, mounted at the original path |
| PersistentVolumeClaim, StatefulSet volumeClaimTemplates | Named volume `<pvc name>` |
| emptyDir | Anonymous volume (tmpfs if `medium: Memory`) |
| hostPath | Bind mount of the same path |
| All workloads | Joined to the same default network |
| Ingress, HPA, PDB, NetworkPolicy, ServiceAccount, Role/RoleBinding, CRD and other unknown kinds | Skipped. One warning per kind tells how many resources were skipped |

#### Limitations

- Helm test hooks (`templates/tests/`) and every resource with a `helm.sh/hook` annotation
  are skipped with a warning, except `pre-install` and `post-install` Jobs.
- CronJobs are skipped. Services whose selector matches no workload are skipped.
- `httpGet` and `tcpSocket` probes are not converted; only `exec` liveness probes are.
- A StatefulSet or DaemonSet always runs as a single replica.
- If two workloads of different kinds have the same name, the second one gets a kind suffix (for example `-statefulset`) with a warning.
- `lookup` returns an empty result, like `helm template`.
- On Windows `hostPath` is written as is, and whether it works is up to Docker Desktop.
  Secret file mode 0600 is not enforced on Windows.

### For Chart developer

As we use Helm's engine, you can use all features from Helm.

But `.Chart` is overrided to `.TeaChart`, and not all values are avaliable in `.TeaChart`.

### For TeaChart developer

TODO

## License

TeaChart is released under the MIT License with additional terms that exclude
Forgejo-related parties. See [LICENSE](LICENSE) for the full text.
