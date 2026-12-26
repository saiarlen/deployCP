package releasechannel

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const (
	stateDir   = "/var/lib/deploycp"
	configDir  = "/etc/deploycp"
	rootFile   = stateDir + "/recovery-public.pem"
	policyFile = stateDir + "/" + Asset
	Pin        = configDir + "/release-public.pem"
	lockFile   = configDir + "/.release-channel.lock"
)

func trusted(path string, dir bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != 0 || info.Mode().Perm()&0022 != 0 || info.IsDir() != dir || !dir && (!info.Mode().IsRegular() || st.Nlink != 1) {
		return fmt.Errorf("unsafe update path %s", path)
	}
	return nil
}

func Read(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxSize+1))
	if len(data) > MaxSize {
		return nil, errors.New("release file too large")
	}
	return data, err
}

func protected(path string) ([]byte, error) {
	if err := trusted(path, false); err != nil {
		return nil, err
	}
	return Read(path)
}

func atomic(path string, data []byte) error {
	if err := trusted(path, false); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".channel-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Chmod(0644); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func locked(fn func() error) error {
	if os.Geteuid() != 0 {
		return errors.New("root required")
	}
	for _, dir := range []string{configDir, stateDir} {
		if err := trusted(dir, true); err != nil {
			return err
		}
	}
	l, err := os.OpenFile(lockFile, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer l.Close()
	if err = trusted(lockFile, false); err != nil {
		return err
	}
	if err = syscall.Flock(int(l.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("release channel busy")
	}
	return fn()
}

// Current allows an expired policy solely as a starting point for recovery.
// An expired policy cannot authorize a package or a new destination.
func Current() (Policy, error) {
	if err := trusted(stateDir, true); err != nil {
		return Policy{}, err
	}
	root, err := protected(rootFile)
	if err != nil {
		return Policy{}, err
	}
	data, err := protected(policyFile)
	if err != nil {
		return Policy{}, err
	}
	return Verify(data, root)
}

func Candidate(data []byte) (Policy, error) {
	current, err := Current()
	if err != nil {
		return Policy{}, err
	}
	root, err := protected(rootFile)
	if err != nil {
		return Policy{}, err
	}
	next, err := Verify(data, root)
	if err != nil {
		return Policy{}, err
	}
	return next, current.Accept(next, time.Now())
}

func checkPin(p Policy) error {
	data, err := protected(Pin)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, []byte(p.PublicKey)) {
		return errors.New("release pin disagrees with signed policy")
	}
	return nil
}

func packaged(dir string) (Policy, []byte, []byte, error) {
	root, err := Read(filepath.Join(dir, "recovery-public.pem"))
	if err != nil {
		return Policy{}, nil, nil, err
	}
	data, err := Read(filepath.Join(dir, Asset))
	if err != nil {
		return Policy{}, nil, nil, err
	}
	p, err := Verify(data, root)
	if err == nil {
		err = p.Live(time.Now())
	}
	return p, root, data, err
}

// Enrollment runs only from a trusted install or a verified migration
// package. Never replace an existing root or reset an enrolled installation.
func initChannel(dir string, legacy bool) error {
	return locked(func() error {
		excluded := configDir + "/config.env"
		if legacy {
			excluded = "/opt/deploycp/scripts/linux/" + Asset
			if err := trusted(configDir+"/config.env", false); err != nil {
				return err
			}
		}
		for _, path := range []string{rootFile, policyFile, excluded} {
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("refusing to initialize over %s", path)
			}
		}
		p, root, data, err := packaged(dir)
		if err != nil {
			return err
		}
		if err = checkPin(p); err != nil {
			return err
		}
		if err = atomic(rootFile, root); err != nil {
			return err
		}
		return atomic(policyFile, data)
	})
}

// An interrupted fresh install can already have the recovery root. Match
// the verified package byte for byte and finish only the missing policy.
func resumeInit(dir string) error {
	return locked(func() error {
		if err := trusted(configDir+"/install.pending", false); err != nil {
			return err
		}
		if _, err := os.Lstat(configDir + "/config.env"); !errors.Is(err, os.ErrNotExist) {
			return errors.New("cannot resume enrollment on a configured host")
		}
		p, root, data, err := packaged(dir)
		if err != nil {
			return err
		}
		if err := checkPin(p); err != nil {
			return err
		}
		if have, err := protected(rootFile); err != nil || !bytes.Equal(have, root) {
			return errors.New("recovery root differs from interrupted installation")
		}
		have, err := protected(policyFile)
		if errors.Is(err, os.ErrNotExist) {
			return atomic(policyFile, data)
		}
		if err != nil || !bytes.Equal(have, data) {
			return errors.New("channel policy differs from interrupted installation")
		}
		return nil
	})
}

// Advance the high-water mark first. A crash before the PEM mirror is written
// blocks installs until the operator explicitly imports the same signed file.
// Package rollback must never resurrect the previous signer.
func Activate(data []byte, repair bool) error {
	return locked(func() error {
		next, err := Candidate(data)
		if err != nil {
			return err
		}
		current, err := Current()
		if err != nil {
			return err
		}
		if next == current {
			if err = checkPin(next); err == nil || !repair {
				return err
			}
		} else {
			if err = atomic(policyFile, data); err != nil {
				return err
			}
		}
		return atomic(Pin, []byte(next.PublicKey))
	})
}

func Target(current, version string) (Policy, error) {
	p, err := Current()
	if err != nil {
		return Policy{}, err
	}
	if err = p.Live(time.Now()); err != nil {
		return Policy{}, err
	}
	if !p.Allows(version, current) {
		return Policy{}, errors.New("release must be stable, newer than installed, and at or above the signed minimum")
	}
	if err = checkPin(p); err != nil {
		return Policy{}, err
	}
	return p, nil
}

func Command(args []string) error {
	if os.Geteuid() != 0 {
		return errors.New("root required")
	}
	switch {
	case len(args) == 2 && (args[0] == "init" || args[0] == "enroll"):
		if err := initChannel(args[1], args[0] == "enroll"); err != nil {
			return err
		}
	case len(args) == 1 && args[0] == "repo":
		// Print the verified installed repository below.
	case len(args) == 2 && args[0] == "resume-init":
		if err := resumeInit(args[1]); err != nil {
			return err
		}
	case len(args) == 3 && args[0] == "preflight":
		p, _, _, err := packaged(args[1])
		if err != nil {
			return err
		}
		if !Stable(args[2]) || Newer(p.Minimum, args[2]) {
			return errors.New("install requires a stable version at or above the signed minimum")
		}
		fmt.Print(p.PublicKey)
		return nil
	case len(args) == 2 && (args[0] == "import" || args[0] == "accept"):
		data, err := Read(args[1])
		if err != nil {
			return err
		}
		if err = Activate(data, args[0] == "import"); err != nil {
			return err
		}
	case len(args) == 1 && args[0] == "url":
		p, err := Current()
		if err != nil {
			return err
		}
		fmt.Println(p.URL())
		return nil
	case len(args) == 3 && args[0] == "target":
		p, err := Target(args[1], args[2])
		if err != nil {
			return err
		}
		fmt.Println(p.Repository)
		return nil
	default:
		return errors.New("usage: deploycp release-channel import <signed-file>")
	}
	p, err := Current()
	if err != nil {
		return err
	}
	fmt.Println(p.Repository)
	return nil
}
