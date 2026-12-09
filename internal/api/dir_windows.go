package api

// privateDir: on Windows the state folder (%LOCALAPPDATA%\rdl) is
// user-only through its inherited ACL.
func privateDir(string) error { return nil }
