package main

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func getReleaseInfo() map[string]interface{} {
	url := "https://api.github.com/repos/xmreur/prysm/releases/latest"
	resp, err := http.Get(url)
	if err != nil {
		panic("Something went wrong when reaching GitHub for updates")
	}
	defer resp.Body.Close()
	code := resp.StatusCode
	if http.StatusText(code) != "OK" {
		panic("Something went wrong when reaching GitHub for updates")
	}
	var data map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		panic("GitHub Release data got corrupted or is invalid")
	}

	return data
}

func main() {
	releaseInfo := getReleaseInfo()

	// Type assertion needed
	tag_name := releaseInfo["tag_name"]
	fmt.Println(tag_name)

	assets := releaseInfo["assets"].([]interface{})
	operating_system := runtime.GOOS
	
	download_url := ""
	

	for _, a := range assets {
		asset := a.(map[string]interface{})

		name := asset["name"].(string)
		name = strings.ToLower(name)

		if strings.Contains(name, operating_system) {
			download_url = asset["browser_download_url"].(string)
			break;
		}
	}

	if (download_url == "") {
		panic("Couldn't find any download url, either the release doesn't have it or your OS is not supported yet\n");
	}

	fileName := downloadZip(download_url);
	println("Download completed:", fileName);

	unzip(fileName, "update_files");
	
	appDir, err := os.Getwd();
	if err != nil {
		panic("No CWD\n")
	}

	exePath, err := os.Executable()
	if err != nil {
		panic("No CWD\n")
	}

	
	appPath := filepath.Dir(exePath)

	if err := replaceFiles("update_files", appDir); err != nil {
		panic("Failed to replace old files with updated files\n")
	}

	os.Remove(fileName)
	os.RemoveAll("update_files")

	mainAppExec := ""
	if runtime.GOOS == "windows" {
		mainAppExec = "prysm.exe"
	} else {
		mainAppExec = "prysm"
	}

	print(filepath.Join(appDir, mainAppExec))
	print(filepath.Join(appPath, mainAppExec))

	err = exec.Command(filepath.Join(appDir, mainAppExec)).Start()
	if err != nil {
		panic("Failed to restart app");
	}
}
	
func downloadZip(downloadurl string) string {
	resp, err := http.Get(downloadurl)

	fileName := strings.Split(downloadurl, "/")[len(strings.Split(downloadurl, "/"))-1]

	if err != nil {
		panic("Error while downloading update zip\n")
	}
	defer resp.Body.Close()

	out, err := os.Create(fileName)
	if err != nil {
		panic("Error while creating update destination file\n")
	}
	defer out.Close()

	_, err = io.Copy(out, resp.Body)
	if err != nil {
		panic("Error while copying update to disk\n")
	}

	return fileName;
}

func unzip(src, dest string) error {
    r, err := zip.OpenReader(src)
    if err != nil {
        return err
    }
    defer r.Close()

    for _, f := range r.File {
        fpath := filepath.Join(dest, f.Name)

        if f.FileInfo().IsDir() {
            os.MkdirAll(fpath, f.Mode())
            continue
        }

        if err := os.MkdirAll(filepath.Dir(fpath), os.ModePerm); err != nil {
            return err
        }

        inFile, err := f.Open()
        if err != nil {
            return err
        }
        defer inFile.Close()

        outFile, err := os.OpenFile(fpath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, f.Mode())
        if err != nil {
            return err
        }
        defer outFile.Close()

        _, err = io.Copy(outFile, inFile)
        if err != nil {
            return err
        }
    }
    return nil
}

func replaceFiles(src, dest string) error {
    return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
        if err != nil {
            return err
        }

        relPath, err := filepath.Rel(src, path)
        if err != nil {
            return err
        }
        targetPath := filepath.Join(dest, relPath)

        if info.IsDir() {
            return os.MkdirAll(targetPath, info.Mode())
        }

        // Copy file content
        inFile, err := os.Open(path)
        if err != nil {
            return err
        }
        defer inFile.Close()

        outFile, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
        if err != nil {
            return err
        }
        defer outFile.Close()

        _, err = io.Copy(outFile, inFile)
        return err
    })
}