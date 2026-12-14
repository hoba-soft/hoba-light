package agent

import (
	"database/sql"
	"log"
	"sync"

	"github.com/hoba-soft/hoba-light/internal/config"
	"github.com/hoba-soft/hoba-light/internal/model"
	"github.com/hoba-soft/hoba-light/internal/objectapi"
	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
	"github.com/hoba-soft/hoba-light/internal/sourceplugin"
)

type Config = config.Config
type Identity = model.Identity
type File = model.File
type Session = model.Session
type ReferenceFile = model.ReferenceFile
type Reference = model.Reference

const referenceFormat = model.ReferenceFormat

type Agent struct {
	index           func() (*sql.DB, error)
	pendingFiles    sync.Map
	connectSource   sourceplugin.Connect
	crypto          *objectcrypto.Ring
	cacheDir        string
	logRoot         string
	clientName      string
	client          *objectapi.Client
	localRoot       string
	sessionDate     string
	sessionListings map[string]Reference
	excludes        []excludeRule
	chunking        config.Chunking
	workers         int
	logger          *log.Logger
	progress        func(progressUpdate)
}
