package audit

func (l *Logger) usesSystemS3() bool {
	_, ok := l.SystemS3InUse()
	return ok
}
