//go:build !plugin

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/version"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

var appVersion = "v0.9.0"

const (
	latestURL  = "https://api.github.com/repos/hongmengchen/skill-stats/releases/latest"
	downloads  = "https://github.com/hongmengchen/skill-stats/releases/download/"
	binaryName = "skill-stats.exe"
)

type release struct {
	Tag               string `json:"tag_name"`
	Body              string
	Draft, Prerelease bool
	Assets            []struct {
		Name, Digest string
		Size         int64
	}
}

type update struct {
	tag, digest string
	size        int64
}

// Numeric stable tags only. Compare components numerically, including v0.1.10.
var stable = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

func (r release) candidate(current string) (update, error) {
	if r.Draft || r.Prerelease || !stable.MatchString(r.Tag) || !stable.MatchString(current) {
		return update{}, errors.New("无法识别正式版本号")
	}
	if version.Compare("go"+r.Tag[1:], "go"+current[1:]) <= 0 {
		return update{}, nil
	}
	for _, asset := range r.Assets {
		if asset.Name != binaryName {
			continue
		}
		digest, ok := strings.CutPrefix(asset.Digest, "sha256:")
		hash, err := hex.DecodeString(digest)
		if !ok || err != nil || len(hash) != sha256.Size || asset.Size <= 0 || asset.Size > 128<<20 {
			return update{}, errors.New("发布文件缺少有效的校验信息")
		}
		return update{r.Tag, strings.ToLower(digest), asset.Size}, nil
	}
	return update{}, errors.New("新版还没有可用的 Windows 安装包")
}

func fetch(url string, timeout time.Duration) (io.ReadCloser, error) {
	client := http.Client{Timeout: timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" || len(via) > 5 {
			return errors.New("无效的下载重定向")
		}
		return nil
	}}
	resp, err := client.Get(url)
	if err != nil {
		return nil, errors.New("无法连接 GitHub，请检查网络后重试")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GitHub 返回 HTTP %d，请稍后重试", resp.StatusCode)
	}
	return resp.Body, nil
}

type Updater struct {
	busy    sync.Mutex
	pending update
	notes   string
	replace sync.Mutex
	closing bool
}

func (u *Updater) Version() string { return appVersion }

func (u *Updater) Check() (string, error) {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		return "", errors.New("当前仅支持 Windows x64 应用内更新")
	}
	if !u.busy.TryLock() {
		return "", errors.New("正在更新，请稍候")
	}
	defer u.busy.Unlock()
	u.pending = update{}
	u.notes = ""
	body, err := fetch(latestURL, 20*time.Second)
	if err != nil {
		return "", err
	}
	defer body.Close()
	var r release
	if err := json.NewDecoder(io.LimitReader(body, 2<<20)).Decode(&r); err != nil {
		return "", errors.New("无法读取 GitHub 版本信息")
	}
	u.pending, err = r.candidate(appVersion)
	if u.pending.tag != "" {
		u.notes = strings.TrimSpace(r.Body)
	}
	return u.pending.tag, err
}

func (u *Updater) Notes(tag string) string {
	u.busy.Lock()
	defer u.busy.Unlock()
	if tag != u.pending.tag {
		return ""
	}
	return u.notes
}

func (u *Updater) OpenRelease(tag string) error {
	if !stable.MatchString(tag) {
		return errors.New("无效的版本")
	}
	return application.Get().Browser.OpenURL("https://github.com/hongmengchen/skill-stats/releases/tag/" + tag)
}

func (u *Updater) shutdown() {
	// Never exit between moving the current executable and starting its replacement.
	u.replace.Lock()
	defer u.replace.Unlock()
	u.closing = true
}

func (u *Updater) Install(tag string) error {
	if !u.busy.TryLock() {
		return errors.New("正在更新，请稍候")
	}
	defer u.busy.Unlock()
	next := u.pending
	if tag == "" || tag != next.tag {
		return errors.New("请重新检查更新")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	body, err := fetch(downloads+next.tag+"/"+binaryName, 3*time.Minute)
	if err != nil {
		return err
	}
	defer body.Close()
	staged, err := next.stage(filepath.Dir(exe), body)
	if err != nil {
		return err
	}
	defer os.Remove(staged)

	u.replace.Lock()
	if u.closing {
		u.replace.Unlock()
		return errors.New("应用正在关闭")
	}
	err = replaceAndStart(exe, staged)
	if err == nil {
		u.closing = true
	}
	u.replace.Unlock()
	if err != nil {
		return err
	}
	application.Get().Quit()
	return nil
}

func (next update) stage(dir string, body io.Reader) (string, error) {
	file, err := os.CreateTemp(dir, ".skill-stats-*.tmp")
	if err != nil {
		return "", errors.New("无法写入程序目录，请将应用移至可写目录后重试")
	}
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(body, next.size+1))
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil || closeErr != nil || size != next.size || hex.EncodeToString(hash.Sum(nil)) != next.digest {
		os.Remove(file.Name())
		return "", errors.New("下载不完整或 SHA256 校验失败，请重新下载")
	}
	return file.Name(), nil
}

func replaceAndStart(exe, staged string) error {
	backup := exe + "." + appVersion + ".bak"
	if _, err := os.Lstat(backup); !os.IsNotExist(err) {
		return fmt.Errorf("请先移走已有备份 %s", filepath.Base(backup))
	}
	if err := os.Rename(exe, backup); err != nil {
		return errors.New("无法备份应用，请检查目录权限并关闭其他实例")
	}
	err := os.Rename(staged, exe)
	if err == nil {
		cmd := exec.Command(exe)
		cmd.Dir = filepath.Dir(exe)
		if err = cmd.Start(); err == nil {
			cmd.Process.Release()
			return nil
		}
	}
	if restore := os.Rename(backup, exe); restore != nil {
		return fmt.Errorf("更新失败，请从 %s 恢复旧版", backup)
	}
	return fmt.Errorf("更新失败，已恢复旧版。%w", err)
}
