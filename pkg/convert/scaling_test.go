package convert_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/cli"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/convert"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/tohelm"
	appsv1 "k8s.io/api/apps/v1"
	"sigs.k8s.io/yaml"
)

func TestStatefulSetScaleRoundTrip(t *testing.T) {
	fixture, err := os.ReadFile("testdata/ha.yaml")
	require.NoError(t, err)
	for _, replicas := range []int{1, 2, 1} {
		manifest := strings.Replace(string(fixture), "replicas: 3", fmt.Sprintf("replicas: %d", replicas), 1)
		result, err := convert.Convert([]convert.Input{{Name: "ha.yaml", Content: manifest}}, convert.Options{ProjectName: "demo", Namespace: "demo"})
		require.NoError(t, err)
		dir := t.TempDir()
		require.NoError(t, result.Write(dir))
		opts, err := cli.NewProjectOptions([]string{filepath.Join(dir, "compose.yaml")})
		require.NoError(t, err)
		project, err := opts.LoadProject(t.Context())
		require.NoError(t, err)
		first := "cache"
		if replicas > 1 {
			first = "cache-0"
			require.Equal(t, "data-cache-1", project.Services["cache-1"].Volumes[0].Source)
		}
		require.Len(t, project.Volumes, replicas+1)
		require.Equal(t, "data", project.Services[first].Volumes[0].Source)
		require.Equal(t, "demo_data", project.Volumes["data"].Name)

		chart, err := tohelm.Convert(project, "")
		require.NoError(t, err)
		chartDir := t.TempDir()
		require.NoError(t, chart.Write(chartDir))
		ch, err := helmchart.Load(chartDir, helmchart.Source{})
		require.NoError(t, err)
		rendered, err := helmchart.Render(ch, helmchart.RenderOptions{ReleaseName: "demo"})
		require.NoError(t, err)
		var sets []appsv1.StatefulSet
		for _, m := range rendered.Manifests {
			var obj struct {
				Kind string `json:"kind"`
			}
			require.NoError(t, yaml.Unmarshal([]byte(m.Content), &obj))
			require.NotEqual(t, "PersistentVolumeClaim", obj.Kind)
			if obj.Kind == "StatefulSet" {
				var sts appsv1.StatefulSet
				require.NoError(t, yaml.Unmarshal([]byte(m.Content), &sts))
				sets = append(sets, sts)
			}
		}
		require.Len(t, sets, 1)
		spec := sets[0].Spec
		require.Equal(t, int32(replicas), *spec.Replicas)
		require.Len(t, spec.VolumeClaimTemplates, 1)
		claim := spec.VolumeClaimTemplates[0]
		require.Equal(t, "data", claim.Name)
		require.Equal(t, "2Gi", claim.Spec.Resources.Requests.Storage().String())
		require.Equal(t, claim.Name, spec.Template.Spec.Containers[0].VolumeMounts[0].Name)
	}
}
