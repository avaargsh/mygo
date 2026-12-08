package xerj

import "context"

func verifyQualityProcessIdentity(pid int, digest string, args []string, port int) error {
	return verifyMigrationProcessIdentity(context.Background(), pid, digest, args, port)
}
func qualityListenerInode(table []byte, port int) (string, error) {
	return migrationListenerInode(table, port)
}
