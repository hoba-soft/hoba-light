package storage

func (s *Storage) beginWrite(operation string) (func(), error) {
	return s.backend.BeginWrite(operation)
}
func (s *Storage) beginGC() (func(), error) { return s.beginMaintenance("gc") }
func (s *Storage) beginMaintenance(operation string) (func(), error) {
	return s.backend.BeginMaintenance(operation)
}
