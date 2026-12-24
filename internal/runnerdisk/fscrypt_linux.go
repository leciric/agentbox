package runnerdisk

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// keySize is the size of an agent's key: AES-256-XTS takes two 256-bit keys,
// and fscrypt derives each file's from as much.
const keySize = 64

// inLockedPage passes use a page of memory to make a key in, and wipes it
// after. It is outside Go's heap, which copies what it moves, never swapped
// and left out of core dumps: use hands the key to the kernel, the only one to
// keep it.
func inLockedPage(use func(page []byte) error) error {
	page, err := unix.Mmap(-1, 0, os.Getpagesize(), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_PRIVATE|unix.MAP_ANONYMOUS)
	if err != nil {
		return fmt.Errorf("memory for the key: %w", err)
	}
	defer func() { _ = unix.Munmap(page) }()
	defer clear(page)
	if err := unix.Mlock(page); err != nil {
		return fmt.Errorf("locking the key in memory: %w", err)
	}
	_ = unix.Madvise(page, unix.MADV_DONTDUMP)
	return use(page)
}

func ioctl(f *os.File, req uint, arg unsafe.Pointer) error {
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, f.Fd(), uintptr(req), uintptr(arg)); errno != 0 {
		return errno
	}
	return nil
}

// addKeyArg is struct fscrypt_add_key_arg with the raw key after it.
type addKeyArg struct {
	unix.FscryptAddKeyArg
	raw [keySize]byte
}

// fscryptEncrypt makes dir, which must be empty, encrypted by the kernel
// (ext4, f2fs) with a key of its own: everything made under it from now on,
// file contents and names. The key is only in the kernel's memory, until
// forgetKey or a reboot.
func fscryptEncrypt(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	policy := unix.FscryptPolicyV2{
		Version:                   unix.FSCRYPT_POLICY_V2,
		Contents_encryption_mode:  unix.FSCRYPT_MODE_AES_256_XTS,
		Filenames_encryption_mode: unix.FSCRYPT_MODE_AES_256_CTS,
		Flags:                     unix.FSCRYPT_POLICY_FLAGS_PAD_32,
	}
	err = inLockedPage(func(page []byte) error {
		arg := (*addKeyArg)(unsafe.Pointer(&page[0]))
		if _, err := rand.Read(arg.raw[:]); err != nil {
			return err
		}
		arg.Key_spec.Type = unix.FSCRYPT_KEY_SPEC_TYPE_IDENTIFIER
		arg.Raw_size = keySize
		if err := ioctl(f, unix.FS_IOC_ADD_ENCRYPTION_KEY, unsafe.Pointer(arg)); err != nil {
			return fscryptError(err)
		}
		// The kernel answers the key's identifier, a hash of it.
		copy(policy.Master_key_identifier[:], arg.Key_spec.U[:unix.FSCRYPT_KEY_IDENTIFIER_SIZE])
		return nil
	})
	if err != nil {
		return err
	}
	if err := ioctl(f, unix.FS_IOC_SET_ENCRYPTION_POLICY, unsafe.Pointer(&policy)); err != nil {
		_ = removeKey(f, policy.Master_key_identifier)
		return fscryptError(err)
	}
	return nil
}

// fscryptError says what an ioctl's refusal means.
func fscryptError(err error) error {
	switch {
	case errors.Is(err, unix.ENOTTY):
		return errors.New("its filesystem has no fscrypt (ext4 and f2fs do)")
	case errors.Is(err, unix.EOPNOTSUPP):
		// Unmounted: tune2fs changes a mounted one too, but a crash before it
		// is next unmounted replays the journal over the change.
		return errors.New("fscrypt is off for its filesystem: on ext4, unmount the disk and turn it on with `tune2fs -O encrypt <device>` (the kernel needs CONFIG_FS_ENCRYPTION)")
	}
	return fmt.Errorf("fscrypt: %w", err)
}

// keyOf is the identifier of the key dir is encrypted with; ok is false when
// it isn't encrypted with fscrypt.
func keyOf(f *os.File) (id [unix.FSCRYPT_KEY_IDENTIFIER_SIZE]byte, ok bool) {
	arg := unix.FscryptGetPolicyExArg{Size: uint64(unsafe.Sizeof(unix.FscryptPolicyV2{}))}
	if err := ioctl(f, unix.FS_IOC_GET_ENCRYPTION_POLICY_EX, unsafe.Pointer(&arg)); err != nil || arg.Policy[0] != unix.FSCRYPT_POLICY_V2 {
		return id, false
	}
	return (*unix.FscryptPolicyV2)(unsafe.Pointer(&arg.Policy[0])).Master_key_identifier, true
}

// ForgetKey has the kernel wipe the key dir is encrypted with, when it is
// encrypted with fscrypt: from then on nobody can read what is under it,
// root included. Files still open keep their own keys until they are closed.
func ForgetKey(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	id, ok := keyOf(f)
	if !ok {
		return nil
	}
	return removeKey(f, id)
}

func removeKey(f *os.File, id [unix.FSCRYPT_KEY_IDENTIFIER_SIZE]byte) error {
	var arg unix.FscryptRemoveKeyArg
	arg.Key_spec.Type = unix.FSCRYPT_KEY_SPEC_TYPE_IDENTIFIER
	copy(arg.Key_spec.U[:], id[:])
	if err := ioctl(f, unix.FS_IOC_REMOVE_ENCRYPTION_KEY_ALL_USERS, unsafe.Pointer(&arg)); err != nil && !errors.Is(err, unix.ENOKEY) {
		return fmt.Errorf("forgetting the key: %w", err)
	}
	return nil
}
