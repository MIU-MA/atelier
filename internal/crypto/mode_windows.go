package crypto

import "os"

// Windows development uses the state directory's inherited ACL.
func privateMode(os.FileMode) bool { return true }
