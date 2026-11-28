// Package atomicfile publishes fully prepared local files without replacing
// an existing destination. PublishNew requires a staged file on the same
// filesystem and may leave it in place when it uses a hard link. Callers
// remain responsible for removing their staging path.
package atomicfile
