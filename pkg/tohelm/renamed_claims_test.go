// Copyright © 2026 TeaChart Authors

package tohelm

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/xkube"
)

func TestClaimsOfRenamedStatefulSet(t *testing.T) {
	const claim = "persistentVolumeClaim: {claimName: data-my.db-0}"
	set := strings.Replace(namespacedStatefulSet(""), "name: db", "name: my.db", 1)
	idle := strings.Replace(set, "replicas: 2", "replicas: 0", 1)
	hookClaim := func(namespace, name string) string {
		return hooked("helm.sh/hook: pre-install", namespacedClaim(namespace, name))
	}
	job := func(namespace string) string {
		return hooked("helm.sh/hook: pre-upgrade", namespacedDoc(namespace, "batch/v1", "Job", "migrate", "spec: {template: {spec: {restartPolicy: Never, "+namespacedPod(claim)+"}}}"))
	}
	pod := hooked("helm.sh/hook: test", namespacedDoc("", "v1", "Pod", "check", "spec: {"+namespacedPod(claim)+"}"))
	warning := func(user string) string {
		return user + ": PVC data-my.db-0 is no longer a claim of StatefulSet my.db, which is renamed to my-db and uses PVC data-my-db-0 instead; " +
			"if they shared the claim, they no longer do, rename the StatefulSet in the original chart and convert it again"
	}
	for name, tc := range map[string]struct {
		docs   []string
		forget string
		want   []string
	}{
		"Deployment":                        {docs: []string{set, namespacedDeployment("", "web", claim), hookClaim("", "data-my.db-0")}, want: []string{warning("web")}},
		"Deployment with the new name":      {docs: []string{set, namespacedDeployment("", "web", claim)}},
		"CronJob":                           {docs: []string{set, namespacedCronJob("", "backup", claim)}, want: []string{warning("CronJob backup")}},
		"saved Job":                         {docs: []string{set, job("")}, want: []string{warning("Job migrate")}},
		"saved Pod":                         {docs: []string{set, pod}, want: []string{warning("Pod check")}},
		"no replicas":                       {docs: []string{idle, namespacedCronJob("", "backup", claim)}, want: []string{warning("CronJob backup")}},
		"several users":                     {docs: []string{set, job(""), namespacedDeployment("", "web", claim), hookClaim("", "data-my.db-0"), namespacedCronJob("", "backup", claim)}, want: []string{warning("CronJob backup"), warning("Job migrate"), warning("web")}},
		"Deployment of another namespace":   {docs: []string{set, namespacedDeployment("other", "web", claim), hookClaim("other", "data-my.db-0")}},
		"CronJob of another namespace":      {docs: []string{set, namespacedCronJob("other", "backup", claim)}},
		"saved Job of another namespace":    {docs: []string{set, job("other")}},
		"namespace of the Deployment lost":  {docs: []string{set, namespacedDeployment("other", "web", claim), hookClaim("other", "data-my.db-0")}, forget: "web", want: []string{warning("web")}},
		"namespace of the StatefulSet lost": {docs: []string{set, namespacedCronJob("other", "backup", claim)}, forget: "my.db", want: []string{warning("CronJob backup")}},
		"not renamed":                       {docs: []string{namespacedStatefulSet(""), namespacedDeployment("", "web", strings.Replace(claim, "my.db", "db", 1)), namespacedCronJob("", "backup", strings.Replace(claim, "my.db", "db", 1))}},
	} {
		t.Run(name, func(t *testing.T) {
			p := produceOptions(t, strings.Join(tc.docs, ""), convert.Options{NoSymlinks: true})
			for key, svc := range p.Services {
				if tc.forget != "" && strings.HasPrefix(key, tc.forget) {
					delete(svc.Extensions[xkube.Key].(object)["container"].(object), "pod")
					for _, volume := range p.Volumes {
						delete(volume.Extensions[xkube.Key].(object), "claim")
					}
				}
			}
			r, err := Convert(p, "")
			require.NoError(t, err)
			var got []string
			for _, message := range messagesOf(r, convert.WarningSkip) {
				if strings.Contains(message, "PVC") {
					got = append(got, message)
				}
			}
			require.Equal(t, tc.want, got)
			require.False(t, slices.ContainsFunc(messagesOf(r, convert.WarningNotice), func(message string) bool { return strings.Contains(message, "no longer a claim") }))
		})
	}
}
