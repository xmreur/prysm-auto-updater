package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Usage is the documented contract with the Prysm desktop app:
//
//	prysm-updater-<platform> --url <package_download_url> --install-dir <app_directory>
//
// The main app exits after spawning the updater so files can be replaced.
func main() {
	urlFlag := flag.String("url", "", "Direct URL of the platform package (zip, tar.gz)")
	installDir := flag.String("install-dir", "", "Directory containing the installed app")
	flag.Parse()

	if *urlFlag == "" || *installDir == "" {
		log.Fatal("usage: prysm-updater-<platform> --url <package url> --install-dir <app directory>")
	}

	if err := run(*urlFlag, *installDir); err != nil {
		log.Fatalf("update failed: %v", err)
	}
}

func run(packageURL, installDir string) error {
	tmpDir, err := os.MkdirTemp("", "prysm-update-")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	archivePath := filepath.Join(tmpDir, "package")
	if err := downloadFile(packageURL, archivePath); err != nil {
		return err
	}

	extractDir := filepath.Join(tmpDir, "extracted")
	if err := extractArchive(archivePath, extractDir); err != nil {
		return fmt.Errorf("extract package: %w", err)
	}

	payload, err := payloadRoot(extractDir, installDir)
	if err != nil {
		return err
	}

	if err := replaceContents(payload, installDir); err != nil {
		return fmt.Errorf("install files into %s: %w", installDir, err)
	}

	if err := relaunchApp(installDir); err != nil {
		return fmt.Errorf("relaunch app: %w", err)
	}
	return nil
}

func downloadFile(url, dest string) error {
	log.Printf("downloading %s", url)
	resp, err := http.Get(url)
	if err != nil {
		return fmt.Errorf("download %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %s", url, resp.Status)
	}

	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, resp.Body); err != nil {
		return err
	}
	return nil
}

// extractArchive detects the archive format from its magic bytes and
// extracts it into dest, guarding against path traversal.
func extractArchive(archivePath, destDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()

	magic := make([]byte, 4)
	n, _ := io.ReadFull(f, magic)
	magic = magic[:n]

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}

	switch {
	case n >= 3 && magic[0] == 'P' && magic[1] == 'K' && (magic[2] == 3 || magic[2] == 5 || magic[2] == 7):
		return extractZipFile(f, destDir)
	case n >= 2 && magic[0] == 0x1f && magic[1] == 0x8b:
		return extractTarGz(f, destDir)
	default:
		// Fall back on the file name in case the URL has no content magic
		// (e.g. some redirects or mangled storage).
		if strings.HasSuffix(strings.ToLower(archivePath), ".tar.gz") ||
			strings.HasSuffix(strings.ToLower(archivePath), ".tgz") {
			return extractTarGz(f, destDir)
		}
		return fmt.Errorf("unsupported package format for %s", filepath.Base(archivePath))
	}
}

func extractZipFile(f *os.File, destDir string) error {
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	zr, err := zip.NewReader(f, fi.Size())
	if err != nil {
		return err
	}
	for _, zf := range zr.File {
		target, err := safeJoin(destDir, zf.Name)
		if err != nil {
			return err
		}
		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(target, zf.Mode()); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), os.ModePerm); err != nil {
			return err
		}
		in, err := zf.Open()
		if err != nil {
			return err
		}
		err = copyFromReader(in, target, zf.Mode())
		in.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func extractTarGz(r io.Reader, destDir string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		switch hdr.Typeflag {
		case tar.TypeDir, tar.TypeReg:
			target, err := safeJoin(destDir, hdr.Name)
			if err != nil {
				return err
			}
			if hdr.Typeflag == tar.TypeDir {
				if err := os.MkdirAll(target, os.FileMode(hdr.Mode)); err != nil {
					return err
				}
				continue
			}
			if err := os.MkdirAll(filepath.Dir(target), os.ModePerm); err != nil {
				return err
			}
			if err := copyFromReader(tr, target, os.FileMode(hdr.Mode)); err != nil {
				return err
			}
		case tar.TypeSymlink, tar.TypeLink:
			// Bundle contents are regular files; links are skipped.
		case tar.TypeXGlobalHeader, tar.TypeXHeader:
			// Extended headers, ignored.
		default:
			// Ignore unknown entry types.
		}
	}
	return nil
}

func safeJoin(base, name string) (string, error) {
	target := filepath.Join(base, filepath.FromSlash(name))
	cleanBase := filepath.Clean(base)
	if target != cleanBase && !strings.HasPrefix(target, cleanBase+string(os.PathSeparator)) {
		return "", fmt.Errorf("illegal path in archive: %s", name)
	}
	return target, nil
}

func copyFromReader(r io.Reader, dest string, mode os.FileMode) error {
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, r)
	return err
}

// payloadRoot returns the directory inside the extracted archive whose
// contents should be merged into the install dir.
//
// Windows/Linux packages unpack their files at the archive root. macOS
// packages contain a single <Name>.app bundle, which must be merged into the
// (also .app) install directory rather than nested inside it.
func payloadRoot(extractDir, installDir string) (string, error) {
	entries, err := os.ReadDir(extractDir)
	if err != nil {
		return "", err
	}

	var singleDir string
	dirCount := 0
	fileCount := 0
	for _, e := range entries {
		if e.IsDir() {
			dirCount++
			singleDir = e.Name()
		} else {
			fileCount++
		}
	}

	if dirCount == 1 && fileCount == 0 {
		installBase := strings.ToLower(filepath.Base(installDir))
		if strings.HasSuffix(installBase, ".app") && strings.HasSuffix(strings.ToLower(singleDir), ".app") {
			return filepath.Join(extractDir, singleDir), nil
		}
		if strings.EqualFold(singleDir, filepath.Base(installDir)) {
			return filepath.Join(extractDir, singleDir), nil
		}
	}

	return extractDir, nil
}

// replaceContents replaces the contents of dest (created if needed) with the
// contents of src, removing stale entries in dest not present in src so old
// bundle files do not linger.
func replaceContents(src, dest string) error {
	if err := os.MkdirAll(dest, os.ModePerm); err != nil {
		return err
	}

	if err := filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dest, rel)

		if info.IsDir() {
			return os.MkdirAll(target, os.ModePerm)
		}

		if info.Mode()&os.ModeSymlink != 0 {
			return nil
		}

		in, err := os.Open(path)
		if err != nil {
			return err
		}

		if err := os.MkdirAll(filepath.Dir(target), os.ModePerm); err != nil {
			in.Close()
			return err
		}
		out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode())
		if err != nil {
			in.Close()
			return err
		}
		_, copyErr := io.Copy(out, in)
		out.Close()
		in.Close()
		return copyErr
	}); err != nil {
		return err
	}

	return removeStale(src, dest)
}

func removeStale(src, dest string) error {
	return filepath.Walk(dest, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dest, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if _, err := os.Lstat(filepath.Join(src, rel)); os.IsNotExist(err) {
			if info.IsDir() {
				return os.RemoveAll(path)
			}
			return os.Remove(path)
		}
		return nil
	})
}

func relaunchApp(installDir string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command(filepath.Join(installDir, "prysm.exe")).Start()
	case "darwin":
		return exec.Command("open", installDir).Start()
	default:
		return exec.Command(filepath.Join(installDir, "prysm")).Start()
	}
}
