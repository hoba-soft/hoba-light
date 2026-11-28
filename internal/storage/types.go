package storage

import (
	"github.com/hoba-soft/hoba-light/internal/model"
	"github.com/hoba-soft/hoba-light/internal/objectcrypto"
)

type Identity = model.Identity
type File = model.File
type Session = model.Session

type Storage struct {
	crypto             *objectcrypto.Ring
	backend            storageBackend
	retention          Retention
	trashRetentionDays int
	progress           func(progressUpdate)
}
