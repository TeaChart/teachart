# Upgrades and rollback

English | [简体中文](zh-CN/upgrade-rollback.md) | [日本語](ja/upgrade-rollback.md)

[Back to the homepage](../README.md)

## Preview an upgrade

`teachart diff` and `teachart upgrade --dry-run` show how an upgrade would change the generated files. Both give the same result:

``` bash
teachart diff --version 1.1.0 --set logLevel=debug
teachart upgrade --version 1.1.0 --set logLevel=debug --dry-run
```

``` text
Comparing revision 3 (demo 1.0.0) with demo 1.1.0

--- compose.yaml (revision 3)
+++ compose.yaml (upgrade)
@@ -2,6 +2,6 @@
 services:
   web:
     environment:
-      DB_PASSWORD: '*** (old)'
-      LOG_LEVEL: info
+      DB_PASSWORD: '*** (new)'
+      LOG_LEVEL: debug
     image: nginx

files/secret-web/token.txt: changed (content hidden)
```

The preview compares all generated files of the installed revision, as saved in the history, with a new render. It does not write to the project directory or need Docker. The exit code is `0` whether or not there are differences.

`diff` accepts the `upgrade` flags that affect rendering, but no service names or container flags. `upgrade --dry-run` accepts both, but they do not affect the preview: `upgrade SERVICE... --dry-run` still shows all files. Only the syntax of container flags is checked, not whether the services you name, including in `--scale`, exist.

Secrets are masked by default. Use `--show-secrets` to show them (on `upgrade`, only together with `--dry-run`). For Helm charts, the old values of environment variables that the new version removes are masked too, because their origin is no longer known. Masking relies on names and origins and **cannot find every secret**, so check the output before sharing it.

Also note:

- For projects installed by a TeaChart version without the history feature, there is nothing to compare with until the next successful upgrade. Until then, use `teachart template` to see the new output.
- `helm upgrade --dry-run` prints the full rendered output, while TeaChart prints the differences. Use `teachart template` for the full output.
- Fetching a chart may use the network and update the chart cache or repository checkout outside the project directory.
- A preview does not run any Jobs.
- The real upgrade can differ from the preview if templates use random values or the current time, or if the chart source changes in between.

## History and rollback

`history` lists the revisions created by `install`, `upgrade` and `rollback`, newest first. It does not need Docker.

``` bash
teachart history
```

``` text
REVISION  UPDATED               STATUS      CHART  CHART VERSION  APP VERSION  DESCRIPTION
4         2026-12-23T10:30:00Z  deployed    demo   1.0.0          1.0          Rollback to 2
3         2026-12-23T10:20:00Z  failed      demo   1.1.0          1.1          Upgrade
2         2026-12-23T10:10:00Z  superseded  demo   1.0.0          1.0          Upgrade
1         2026-12-23T10:00:00Z  superseded  demo   1.0.0          1.0          Install
```

| Status | Meaning |
| --- | --- |
| `deployed` | The current revision |
| `superseded` | Succeeded, then replaced by a later revision |
| `failed` | The operation failed |
| `pending` | In progress, or interrupted before it finished |

`rollback` restores the files of an earlier successful revision and starts its services. It does not download the chart, and it saves the result as a new revision.
Neither `rollback` nor an automatic rollback runs [hook Jobs](helm-charts.md#hook-jobs), and the other services do not wait for them.

``` bash
teachart rollback
teachart rollback 2 --wait
```

Without `REVISION`, the target depends on the latest operation:

- After a success, it is the previous successful revision. Running `rollback` twice therefore switches back again. Pass `REVISION` to go further back.
- After a failed or interrupted install or upgrade, it is the last deployed revision.
- After a failed or interrupted rollback, it is the same target again.

By default, a failed upgrade is not rolled back automatically. The install record stays at the last successful revision, and the error suggests `teachart rollback` if there is a revision to return to.

Add `--rollback-on-failure` (off by default) to return to that revision automatically when an upgrade fails:

``` bash
teachart upgrade --version 1.2.3 --wait --rollback-on-failure
```

- **What counts as a failure:** an error after the upgrade starts changing project files, such as a failed image pull, a port conflict, an unhealthy dependency or a failed upgrade Job. Earlier errors, such as a render error, leave the project unchanged, so no rollback is needed.
- **With `--wait`:** crashes, unhealthy containers and wait timeouts also count. Without it, a container that crashes after starting may not count as a failure.
- **Jobs without a hook:** with `--wait`, such a Job can be treated as failed even when it exits with `0`, if no other service depends on it. This triggers the rollback and can also make the rollback's own wait fail.
- **Result:** the failed upgrade is recorded in the history as `failed`, and may be removed once the history is full. The rollback is saved as a new revision, and the command still exits with a non-zero code. If the rollback fails too, both errors are shown together with how to recover manually.
- **Refused up front:** the upgrade does not start if the current revision cannot be restored, for example because it has no history.
- **Not restored:** data in volumes is not restored and database migrations are not undone. `--scale` values are not kept in the rollback.
- It cannot be combined with `--no-start`.

`rollback` accepts the same deployment flags as `upgrade`, but no values, chart version or authentication flags.

The history is stored in `teachart-history` in the temporary directory and keeps up to 10 revisions. Installing again continues the revision numbers.
It contains your values and the generated files, so **it may contain passwords**. The directory has mode `0700` and its files `0600`. Repository credentials passed via authentication flags are not saved.
For projects installed by a TeaChart version without this feature, the history starts at the next upgrade. You cannot roll back to the revision before it.

A rollback has these limits:

- Data in volumes is not restored, and database migrations are not undone. The older version may not work with the changed data.
- Revisions saved by a TeaChart version that skipped upgrade Jobs do not record hooks. Their `post-install` Jobs cannot be told apart from Jobs without a hook, so they run again.
- Images are not stored. A missing image is pulled, and a tag such as `latest` may now point to a newer image.
- `--scale` values are not saved. Pass them again.
- `${VAR}` in TeaChart charts uses the current environment.
- Files outside the temporary directory are not restored.
- A TeaChart chart cannot be rolled back to a revision from before the project directory was moved.
