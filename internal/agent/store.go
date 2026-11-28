package agent

import (
	"io"
	"log"

	"github.com/hoba-soft/hoba-light/internal/objectapi"
)

func New(client *objectapi.Client, localRoot string) *Agent {
	return &Agent{client: client, localRoot: localRoot, logger: log.New(io.Discard, "", 0)}
}
func (s *Agent) Backup(source string) (string, error)       { return s.backup(source) }
func (s *Agent) Restore(args []string, out io.Writer) error { return s.restoreCommand(args, true, out) }

func (s *Agent) List(args []string, out io.Writer) error { return s.list(args, out) }
