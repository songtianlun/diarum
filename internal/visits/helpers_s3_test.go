package visits

func (t *Tracker) usesSystemS3() bool {
	_, ok := t.SystemS3InUse()
	return ok
}
