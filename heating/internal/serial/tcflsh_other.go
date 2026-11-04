//go:build linux && !(mips || mipsle || mips64 || mips64le)

package serial

// The asm-generic value, used by x86 and arm.
const tcflsh = 0x540B
