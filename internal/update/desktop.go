package update

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Linux apps that install.sh of `mygo build` installed have their desktop
// entry, and the MIME package of the file types they define, registered for
// the user in $XDG_DATA_HOME: the files <name>.desktop and <name>.xml of
// the app, the entry running the executable and showing the icon of the
// install by their absolute paths. PrepareDesktopRefresh registers them again
// after an update, which may change them.

// PrepareDesktopRefresh captures the previous installation's registration before
// the bundle is replaced. The returned function refreshes only that registration
// after a successful update. A missing or unrelated launcher needs no refresh.
func PrepareDesktopRefresh(dir, name string) (func() error, error) {
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		data = filepath.Join(home, ".local", "share")
	}
	entryPath := filepath.Join(data, "applications", name+".desktop")
	registered, err := readRegular(entryPath)
	if err != nil {
		return nil, nil
	}
	exe := registeredExec(string(registered))
	target := filepath.Join(dir, name)
	if exe == "" || filepath.Base(exe) != name || (!sameFile(exe, target) || !sameFile(filepath.Dir(exe), filepath.Dir(target))) {
		return nil, nil
	}
	// Retain the path the installer used, including a linked parent directory.
	dir = filepath.Dir(exe)
	previousMIME, err := readRegular(filepath.Join(dir, name+".xml"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	hadMIME := err == nil
	return func() error {
		current, err := readRegular(entryPath)
		if err != nil || !bytes.Equal(current, registered) {
			return nil
		}
		if !sameFile(exe, target) || !sameFile(filepath.Dir(exe), filepath.Dir(target)) {
			return nil
		}
		packaged, err := readRegular(filepath.Join(dir, name+".desktop"))
		if err != nil {
			return err
		}
		mimePath := filepath.Join(data, "mime", "packages", name+".xml")
		mime, err := readRegular(filepath.Join(dir, name+".xml"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		hasMIME := err == nil
		old, oldErr := readRegular(mimePath)
		owned := hadMIME && oldErr == nil && bytes.Equal(previousMIME, old)
		absent := errors.Is(oldErr, fs.ErrNotExist)
		// Match install.sh: a same-name MIME file is not proof of ownership.
		// Refuse to replace a collision, and never remove an unrelated package.
		if hasMIME && !owned && !absent {
			return errors.New("registered MIME package does not belong to the previous installation")
		}
		if entry := desktopEntry(string(packaged), dir, name); entry != string(current) {
			if err := replaceRegular(entryPath, []byte(entry)); err != nil {
				return err
			}
			runTool("update-desktop-database", filepath.Join(data, "applications"))
		}
		switch {
		case hasMIME && (absent || !bytes.Equal(mime, old)):
			if err := os.MkdirAll(filepath.Dir(mimePath), 0o755); err != nil {
				return err
			}
			if err := replaceRegular(mimePath, mime); err != nil {
				return err
			}
		case !hasMIME && owned:
			if err := os.Remove(mimePath); err != nil {
				return err
			}
		default:
			return nil
		}
		runTool("update-mime-database", filepath.Join(data, "mime"))
		return nil
	}, nil
}

// readRegular refuses links and special files at the registration leaf. A
// linked XDG directory is allowed; a linked registration is not owned by us.
func readRegular(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("desktop registration is not a regular file")
	}
	return os.ReadFile(path)
}

// Replace the directory entry, not the inode contents: an existing hard link
// must not cause a write to an unrelated file, nor leave a half-written file.
func replaceRegular(path string, content []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".mygo-desktop-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0o644); err == nil {
		_, err = f.Write(content)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// desktopEntry returns packaged, the desktop entry of the app in dir whose
// executable is name, running the executable and showing the icon by their
// paths, as install.sh makes it.
func desktopEntry(packaged, dir, name string) string {
	icon := dir + "/" + name + ".png"
	_, err := os.Stat(icon)
	var b strings.Builder
	for line := range strings.Lines(packaged) {
		line = strings.TrimSuffix(line, "\n")
		if rest, ok := strings.CutPrefix(line, "Exec="+name); ok && (rest == "" || rest[0] == ' ') {
			line = `Exec="` + dir + "/" + name + `"` + rest
		} else if line == "Icon="+name && err == nil {
			line = "Icon=" + icon
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

// registeredExec returns the executable of a desktop entry install.sh
// registered: the quoted path of its Exec key.
func registeredExec(entry string) string {
	section, seen := "legacy", false
	var exe string
	for line := range strings.SplitSeq(entry, "\n") {
		if line == "[Desktop Entry]" {
			if section != "legacy" || seen {
				return ""
			}
			section = "main"
		} else if strings.HasPrefix(line, "[") {
			section = "other"
		} else if rest, ok := strings.CutPrefix(line, "Exec="); ok && section != "other" {
			if seen {
				return ""
			}
			seen = true
			if strings.HasPrefix(rest, `"`) {
				path, tail, ok := strings.Cut(rest[1:], `"`)
				if !ok || (tail != "" && !strings.HasPrefix(tail, " ")) {
					return ""
				}
				exe = path
			} else {
				exe = strings.SplitN(rest, " ", 2)[0]
			}
			if !filepath.IsAbs(exe) {
				return ""
			}
		}
	}
	return exe
}

func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// runTool runs a tool that updates the desktop's caches, when it is
// installed; desktops also notice the files change.
func runTool(name string, args ...string) {
	if path, err := exec.LookPath(name); err == nil {
		_ = exec.Command(path, args...).Run()
	}
}
