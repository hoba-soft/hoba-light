package agent

import "github.com/hoba-soft/hoba-light/internal/config"

type excludeRule = config.ExcludeRule

func compileExcludes(patterns []string) ([]excludeRule, error) {
	return config.CompileExcludes(patterns)
}
func excluded(rules []excludeRule, relative string, directory bool) bool {
	return config.Excluded(rules, relative, directory)
}
