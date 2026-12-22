package convert

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/compose-spec/compose-go/v2/types"
	"github.com/stretchr/testify/require"
	"github.com/yp05327/teachart/pkg/helmchart"
)

func TestPhaseOneChart(t *testing.T) {
	ch, err := helmchart.Load("../../tests/data/helm-chart", helmchart.Source{})
	require.NoError(t, err)
	rendered, err := helmchart.Render(ch, helmchart.RenderOptions{ReleaseName: "demo1"})
	require.NoError(t, err)
	var inputs []Input
	for _, m := range rendered.Manifests {
		inputs = append(inputs, Input(m))
	}
	result, err := Convert(inputs, Options{ProjectName: "demo1"})
	require.NoError(t, err)
	project := result.Project
	project.Extensions = nil
	for name, svc := range project.Services {
		svc.Extensions = nil
		project.Services[name] = svc
	}
	for name, v := range project.Volumes {
		v.Extensions = nil
		project.Volumes[name] = v
	}
	undoAllowedChanges(t, result)
	content, err := result.MarshalYAML()
	require.NoError(t, err)
	want, err := os.ReadFile("testdata/phase1/compose.yaml")
	require.NoError(t, err)
	require.Equal(t, string(want), string(content))
	paths, err := filepath.Glob("testdata/phase1/files/*/*")
	require.NoError(t, err)
	require.Len(t, result.Files, len(paths))
	for _, file := range result.Files {
		want, err := os.ReadFile(filepath.Join("testdata/phase1", file.Path))
		require.NoError(t, err)
		require.Equal(t, want, file.Content, file.Path)
	}
}

var selectedKeys = regexp.MustCompile("-[0-9a-f]{8}$")

// undoAllowedChanges reverts the only accepted differences from phase one: init services retry
// after a failure, and ConfigMap and Secret directories are mounted whole through links.
func undoAllowedChanges(t *testing.T, result *Result) {
	t.Helper()
	files := map[string]File{}
	for _, file := range result.Files {
		files[file.Path] = file
	}
	project := result.Project
	for name, svc := range project.Services {
		if name == "demo1-web-init-init" {
			require.Equal(t, "on-failure", svc.Restart)
			svc.Restart = "no"
		}
		var volumes []types.ServiceVolumeConfig
		for _, mount := range svc.Volumes {
			dir, generated := strings.CutPrefix(mount.Source, "./files/")
			if !generated {
				volumes = append(volumes, mount)
				continue
			}
			require.True(t, mount.ReadOnly)
			for _, file := range result.Files {
				key, ok := strings.CutPrefix(file.Path, "files/"+dir+"/..data/")
				if !ok {
					continue
				}
				link := path.Join("files", dir, key)
				require.Equal(t, File{Path: link, Content: []byte("..data/" + key), Mode: os.ModeSymlink}, files[link])
				delete(files, link)
				// A directory with selected keys has a suffix, because others can use different keys.
				base := selectedKeys.ReplaceAllString(dir, "")
				old := path.Join("files", base, key)
				source, ref := base+"-"+key, types.FileObjectConfig{File: "./" + old}
				if strings.HasPrefix(dir, "secret-") {
					if project.Secrets == nil {
						project.Secrets = types.Secrets{}
					}
					project.Secrets[source] = types.SecretConfig(ref)
					svc.Secrets = append(svc.Secrets, types.ServiceSecretConfig{Source: source, Target: path.Join(mount.Target, key)})
				} else {
					if project.Configs == nil {
						project.Configs = types.Configs{}
					}
					project.Configs[source] = types.ConfigObjConfig(ref)
					svc.Configs = append(svc.Configs, types.ServiceConfigObjConfig{Source: source, Target: path.Join(mount.Target, key)})
				}
				file.Path = old
				files[old] = file
				delete(files, "files/"+dir+"/..data/"+key)
			}
		}
		svc.Volumes = volumes
		project.Services[name] = svc
	}
	result.Files = nil
	for _, name := range sortedKeys(files) {
		result.Files = append(result.Files, files[name])
	}
}
