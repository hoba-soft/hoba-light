package agent

import (
	"errors"
	"fmt"
	"io"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hoba-soft/hoba-light/internal/config"
	"github.com/hoba-soft/hoba-light/internal/model"
	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
)

func parseBackupArgs(args []string, comment string) (string, string, error) {
	var selected []string
	options := true
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if options && (arg == "--comment" || arg == "-c") {
			if i+1 >= len(args) {
				return "", "", fmt.Errorf("%s requires text", arg)
			}
			i++
			comment = args[i]
			continue
		}
		if options && strings.HasPrefix(arg, "-c=") {
			comment = strings.TrimPrefix(arg, "-c=")
			continue
		}
		if options && strings.HasPrefix(arg, "--comment=") {
			comment = strings.TrimPrefix(arg, "--comment=")
			continue
		}
		if options && arg == "--" {
			options = false
			continue
		}
		if options && strings.HasPrefix(arg, "-") {
			return "", "", fmt.Errorf("unknown backup option %q", arg)
		}
		selected = append(selected, arg)
	}
	if len(selected) > 1 {
		return "", "", errors.New("backup accepts one file or directory")
	}
	explicit := ""
	if len(selected) == 1 {
		explicit = selected[0]
		if explicit == "" {
			return "", "", errors.New("backup source must not be empty")
		}
	}
	return explicit, comment, nil
}

// Resolve before CLI setup and again before writing, including MCP backups.
func explicitBackupSource(dirs []config.Source, explicit string, global *objectcrypto.Profile) (config.Source, int, error) {
	path, err := filepath.Abs(explicit)
	if err != nil {
		return config.Source{}, -1, err
	}
	source := config.Source{Path: path}
	target := canonical(path)
	roots := make([]string, len(dirs))
	nearest := -1
	for i, dir := range dirs {
		root := canonical(filepath.Clean(dir.Path))
		roots[i] = root
		if withinBackupRoot(root, target) && (nearest < 0 || len(root) > len(roots[nearest])) {
			nearest = i
			source.Encryption = dir.Encryption
		}
		if root == target {
			source.Exclude = append(source.Exclude, dir.Exclude...)
		}
	}
	selected := effectiveProfile(source.Encryption, global)
	for i, root := range roots {
		// Check every tie at the nearest root and every covered descendant.
		if (nearest < 0 || root != roots[nearest]) && !withinBackupRoot(target, root) {
			continue
		}
		other := effectiveProfile(dirs[i].Encryption, global)
		// Only the same pending setting can share a future key.
		if selected == other || (selected != nil && other != nil && !selected.Pending() && !other.Pending() && selected.Fingerprint == other.Fingerprint) {
			continue
		}
		return config.Source{}, -1, fmt.Errorf("explicit source overlaps configured directory %q with a different encryption profile; check duplicate paths or back up sources separately", dirs[i].Path)
	}
	return source, nearest, nil
}

func effectiveProfile(p, global *objectcrypto.Profile) *objectcrypto.Profile {
	if p == nil {
		p = global
	}
	if p.Disabled() {
		return nil
	}
	return p
}

func (s *Agent) runBackup(dirs []config.Source, explicit, comment string, output, status io.Writer, progress func(progressUpdate)) (savedBackup, error) {
	if explicit != "" {
		source, _, err := explicitBackupSource(dirs, explicit, s.crypto.WriteProfile())
		if err != nil {
			return savedBackup{}, err
		}
		dirs = []config.Source{source}
	}
	if len(dirs) == 0 {
		return savedBackup{}, errors.New("no backup sources configured: specify backup <path> or set directories in the config")
	}
	writers, err := s.backupWriters(dirs)
	if err != nil {
		return savedBackup{}, err
	}
	lf, err := s.backupLog(time.Now())
	if err != nil {
		return savedBackup{}, err
	}
	defer lf.Close()
	s.logger = log.New(lf, "", log.Ldate|log.Ltime|log.Lmicroseconds|log.LUTC)
	s.logger.Printf("client=%s version=%s platform=%s", s.clientName, Version(), Platform())
	if len(dirs) == 1 {
		dir := dirs[0]
		return s.backupOne(dir, comment, output, status, progress, writers[0])
	}
	return s.backupRun(dirs, comment, output, status, progress, writers)
}

type sourceBackup struct {
	path    string
	display *backupDisplay
	summary backupSummary
	session Session
}

func (s *Agent) scanBackupSource(dir config.Source, status io.Writer, report func(progressUpdate), writer *objectcrypto.Ring, previous *backupRunFiles) (*sourceBackup, error) {
	source, err := filepath.Abs(dir.Path)
	if err != nil {
		return nil, err
	}
	local, err := compileExcludes(dir.Exclude)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	part := &sourceBackup{path: source, display: newBackupDisplay(status, source)}
	global, progress := s.crypto, s.progress
	defer func() { s.crypto, s.progress = global, progress }()
	s.crypto, s.progress = writer, backupProgress(part.display, report)
	part.session, err = s.backupSource(source, &part.summary, slices.Concat(s.excludes, local), previous)
	return part, err
}

func (s *Agent) backupOne(dir config.Source, comment string, output, status io.Writer, progress func(progressUpdate), writer *objectcrypto.Ring) (savedBackup, error) {
	source, err := s.scanBackupSource(dir, status, progress, writer, nil)
	if source == nil {
		return savedBackup{}, err
	}
	part := source.session
	var result savedBackup
	if err == nil {
		part.Comment = comment
		result, err = s.publishBackupSession(part)
	}
	source.display.finish(result.id, err)
	if result.id != "" {
		err = errors.Join(err, source.summary.print(output))
	}
	return result, err
}

func backupProgress(display *backupDisplay, report func(progressUpdate)) func(progressUpdate) {
	if report == nil {
		return display.update
	}
	return func(update progressUpdate) {
		display.update(update)
		report(update)
	}
}

// Each scan reports absolute counters for one source. Offset them by the
// completed sources only for the run observer, leaving the CLI source-local.
func (run *progressUpdate) forSource(report func(progressUpdate), more bool) func(progressUpdate) {
	if report == nil {
		return nil
	}
	base := *run
	return func(p progressUpdate) {
		p.done += base.done
		p.total += base.total
		p.errors += base.errors
		p.addedBytes += base.addedBytes
		p.scanning = p.scanning || more
		*run = p
		report(p)
	}
}

func (s *Agent) backupRun(dirs []config.Source, comment string, output, status io.Writer, report func(progressUpdate), writers []*objectcrypto.Ring) (savedBackup, error) {
	run := Session{
		Directory: model.SourcesDirectory,
		Started:   timestamp(time.Now()),
		Comment:   comment,
		Client:    s.clientName,
		Version:   Version(),
		Platform:  Platform(),
		Files:     []string{},
	}
	previous := &backupRunFiles{files: make(map[string]backupFileResult), directories: make(map[string]string)}
	seen := make(map[string]bool)
	var failures []error
	var summaries []backupSummary
	completed := 0
	fatal := false
	var progress progressUpdate
	for i, entry := range dirs {
		if i > 0 {
			fmt.Fprintln(status)
		}
		more := i+1 < len(dirs)
		scan, scanErr := s.scanBackupSource(entry, status, progress.forSource(report, more), writers[i], previous)
		if scan == nil {
			return savedBackup{}, scanErr
		}
		source, display, part := scan.path, scan.display, scan.session
		if err := s.client.Context.Err(); err != nil {
			display.finishSource(err)
			return savedBackup{}, err
		}

		sourceStatus := part.Status
		switch {
		case scanErr != nil:
			// A source can fail before the scanner reports any files.
			if report != nil {
				progress.operation, progress.current, progress.scanning = "Backup", source, more
				progress.errors++
				report(progress)
			}
			sourceStatus = sessionFailed
			message := fmt.Sprintf("%s: %v", portable(source), scanErr)
			run.Errors = append(run.Errors, message)
			s.logger.Printf("error %s", message)
			failures = append(failures, fmt.Errorf("%s: %w", source, scanErr))
		case part.Status == sessionFailed:
			fatal = true
			scanErr = fmt.Errorf("source failed: %d errors", len(part.Errors))
		default:
			completed++
			if part.Status == sessionCompletedWithErrors {
				scanErr = &partialBackupError{fmt.Errorf("source incomplete: %d errors", len(part.Errors))}
			}
		}
		display.finishSource(scanErr)
		run.Sources = append(run.Sources, model.SessionSource{Path: portable(source), Status: sourceStatus})
		run.Errors = append(run.Errors, part.Errors...)
		for _, id := range part.Files {
			if !seen[id] {
				seen[id] = true
				run.Files = append(run.Files, id)
			}
		}
		if part.Status != "" {
			summaries = append(summaries, scan.summary)
		}
	}
	run.Status = sessionCompleted
	if len(run.Errors) > 0 {
		run.Status = sessionCompletedWithErrors
	}
	if fatal || completed == 0 {
		run.Status = sessionFailed
	}
	result, err := s.publishBackupSession(run)
	if result.id != "" {
		fmt.Fprintf(status, "Session %.8s: %d sources, %d files\n", result.id, len(run.Sources), len(run.Files))
		for _, summary := range summaries {
			err = errors.Join(err, summary.print(output))
		}
	}
	return result, errors.Join(err, errors.Join(failures...))
}

func withinBackupRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Preflight every required key before logs, scanning or publishing any object.
func (s *Agent) backupWriters(dirs []config.Source) ([]*objectcrypto.Ring, error) {
	writers := make([]*objectcrypto.Ring, len(dirs))
	roots := make([]string, len(dirs))
	ids := make([]string, len(dirs))
	for i, source := range dirs {
		p := effectiveProfile(source.Encryption, s.crypto.WriteProfile())
		if p.Pending() {
			return nil, fmt.Errorf("source %s: encryption must be initialized by an interactive backup", source.Path)
		}
		var err error
		writers[i], err = s.crypto.WithProfile(p)
		if err != nil {
			return nil, err
		}
		roots[i] = canonical(filepath.Clean(source.Path))
		if p != nil {
			ids[i] = p.Fingerprint
		}
		for j := 0; j < i; j++ {
			if ids[i] != ids[j] && (withinBackupRoot(roots[i], roots[j]) || withinBackupRoot(roots[j], roots[i])) {
				return nil, fmt.Errorf("overlapping backup sources %q and %q use different encryption profiles", dirs[j].Path, source.Path)
			}
		}
	}
	if err := s.crypto.CheckWrite(); err != nil {
		return nil, err
	}
	for i, writer := range writers {
		if err := writer.CheckWrite(); err != nil {
			return nil, fmt.Errorf("source %s: %w", dirs[i].Path, err)
		}
	}
	return writers, nil
}
