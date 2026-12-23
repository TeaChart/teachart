// Copyright © 2024 TeaChart Authors

package engine

import (
	"github.com/yp05327/teachart/pkg/engine/helm"
	"github.com/yp05327/teachart/pkg/helmchart"
	"github.com/yp05327/teachart/pkg/release"
	"github.com/yp05327/teachart/pkg/values"
	helm_values "helm.sh/helm/v3/pkg/cli/values"
)

type RenderEngine interface {
	Render(valueOpts helm_values.Options, save bool) (map[string]string, error)
	RenderValues(userValues map[string]interface{}, save bool) (map[string]string, error)
	// Outputs checks the rendered files and returns what helm.WriteFiles has to write to the temp
	// directory, sorted by path. It does not touch the disk.
	Outputs(files map[string]string) ([]release.File, error)
	GetConfigPaths(files map[string]string) []string
}

func NewRenderEngine(chartDir string, teachart *values.TeaChart, strict bool, deps helmchart.Dependencies) (RenderEngine, error) {
	return helm.New(chartDir, teachart, strict, deps)
}
