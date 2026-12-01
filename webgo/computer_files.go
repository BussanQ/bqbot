package webgo

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"time"

	"bqbot/internal/driver"
	"bqbot/internal/service"
	"github.com/egoist/mygo"
)

// Only the native picker supplies host paths. The page sees workspace paths.
func uploadComputerFile(api *service.Client, bot, dir string) (bool, error) {
	if !fs.ValidPath(dir) {
		return false, errors.New("工作区目录无效")
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: "上传文件到工作区"})
	if err != nil || len(paths) == 0 {
		return false, err
	}
	f, err := os.Open(paths[0])
	if err != nil {
		return false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("请选择普通文件")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	err = api.UploadWorkspaceFile(ctx, bot, path.Join(dir, filepath.Base(paths[0])), f, info.Size())
	return err == nil, err
}

func downloadComputerFile(api *service.Client, bot, name string) (bool, error) {
	base := path.Base(name)
	if !fs.ValidPath(name) || name == "." || !filepath.IsLocal(base) || filepath.Base(base) != base {
		return false, errors.New("工作区文件名无效")
	}
	dest, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Title: "保存工作区文件", DefaultPath: base})
	if err != nil || dest == "" {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	return savePickedFile(dest, func(w io.Writer) error { return api.DownloadWorkspaceFile(ctx, bot, name, w) })
}

// SaveAttachment writes only to the destination selected in the native dialog.
func (d *Desktop) SaveAttachment(a driver.Attachment) (bool, error) {
	if !driver.ValidFileName(a.Name) || a.MIME != driver.FileMIME || len(a.Data) > 8<<20 {
		return false, errors.New("无效的文件附件")
	}
	data, err := base64.StdEncoding.DecodeString(a.Data)
	if err != nil {
		return false, err
	}
	dest, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Title: "保存对话附件", DefaultPath: a.Name})
	if err != nil || dest == "" {
		return false, err
	}
	return savePickedFile(dest, func(w io.Writer) error { _, err := io.Copy(w, bytes.NewReader(data)); return err })
}

func savePickedFile(dest string, write func(io.Writer) error) (bool, error) {
	// Replace the chosen destination only after receiving all bytes.
	f, err := os.CreateTemp(filepath.Dir(dest), ".bqbot-download-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())
	err = write(f)
	closeErr := f.Close()
	if err != nil {
		return false, err
	}
	if closeErr != nil {
		return false, closeErr
	}
	err = os.Rename(f.Name(), dest)
	return err == nil, err
}
