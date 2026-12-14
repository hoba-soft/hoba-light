package agent

import (
	"fmt"
	"io"
)

func printInfo(c Config, name, transport string, out io.Writer) error {
	_, err := fmt.Fprintf(out, "%s %s %s\nconfig: %s\nstorage: %s\ntransport: %s\n", name, Version(), Platform(), c.Path, c.Endpoint(), transport)
	if err != nil {
		return err
	}
	paths := make([]string, 0, len(c.Directories))
	for _, source := range c.Directories {
		paths = append(paths, source.Path)
	}
	_, err = fmt.Fprintf(out, "\nEffective settings:\n  server: %q\n  directories: %q (%s)\n  workers: %d (%s)\n  exclude: %q (%s)\n", c.Server, paths, c.Sources["directories"], c.Workers, c.Sources["workers"], c.Exclude, c.Sources["exclude"])
	return err
}
