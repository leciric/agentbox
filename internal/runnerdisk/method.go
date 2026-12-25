package runnerdisk

// What an agent's files are encrypted with.
const (
	Off     = "off"
	Fscrypt = "fscrypt"
	DMCrypt = "dm-crypt"
)

// MethodEnv tells the runner how its disk is encrypted: Off, Fscrypt, DMCrypt.
const MethodEnv = "AGENTBOX_RUNNER_DISK_METHOD"
