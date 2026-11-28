package agent

import (
	"fmt"
	"io"
)

func printInfo(c Config, out io.Writer) error {
	_, err := fmt.Fprintf(out, "hobalight-agent %s %s\nconfig: %s\nstorage: %s\ntransport: %s\n", Version(), Platform(), c.Path, c.Storage, c.Transport)
	return err
}
