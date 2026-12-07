package libraries

import "os"

// The group mode bits mask the effective permissions of named POSIX ACL entries.
func verifyStagingACL(_ *os.File) error { return nil }
