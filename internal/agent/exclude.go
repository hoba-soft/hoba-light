package agent

import "github.com/hoba-soft/hoba-light/internal/exclude"

type excludeRule = exclude.Rule

func compileExcludes(patterns []string) ([]excludeRule, error) {
	return exclude.Compile(patterns)
}
