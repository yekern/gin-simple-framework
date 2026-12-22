// filesystem 包的目标用法示例（先定用法，再写设计文档和实现）。
// 目前 filesystem 包还没实现，这个文件暂时不能编译；看的是写法风格。
package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/yekern/gin-simple-framework/config"
	"github.com/yekern/gin-simple-framework/filesystem"
	"github.com/yekern/gin-simple-framework/logging"
)

func main() {
	env := config.NewEnv(".env")
	fsCfg := filesystem.ConfigFromEnv(env)
	logCfg := logging.ConfigFromEnv(env)
	if err := env.Err(); err != nil {
		slog.Error("配置错误", "err", err)
		os.Exit(1)
	}

	logger, closeLog, err := logging.New(logCfg)
	if err != nil {
		slog.Error("日志初始化失败", "err", err)
		os.Exit(1)
	}
	defer closeLog()
	slog.SetDefault(logger)

	appLog := logger.With("component", "app")
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Open 按 FILESYSTEM_DISKS 创建全部磁盘（内置 local / s3，或 RegisterDriver 注册的自定义驱动）
	fs, err := filesystem.Open(ctx, fsCfg, env, logger)
	if err != nil {
		appLog.Error("文件系统初始化失败", "err", err)
		os.Exit(1)
	}
	defer fs.Close()

	disk := fs.Default() // FILESYSTEM_DISKS 的第一个
	appLog.Info("默认磁盘", "name", disk.Name(), "disks", fs.Names())

	// 写入 / 读取（Put 原子替换，不产生半写文件）
	if err := disk.Put(ctx, "notes/hello.txt", []byte("hello"), filesystem.ContentType("text/plain")); err != nil {
		appLog.Error("写入失败", "err", err)
		os.Exit(1)
	}
	data, err := disk.Get(ctx, "notes/hello.txt")
	if errors.Is(err, filesystem.ErrNotFound) {
		appLog.Warn("文件不存在")
	} else if err != nil {
		appLog.Error("读取失败", "err", err)
		os.Exit(1)
	} else {
		appLog.Info("读取成功", "size", len(data))
	}

	// 流式读写：大文件用 Stream，读方负责 Close
	rc, err := disk.GetStream(ctx, "notes/hello.txt")
	if err == nil {
		_, _ = io.Copy(io.Discard, rc)
		_ = rc.Close()
	}
	if err := disk.PutStream(ctx, "notes/big.bin", strings.NewReader("stream data")); err != nil {
		appLog.Error("流式写入失败", "err", err)
		os.Exit(1)
	}

	// 存在性与元信息
	exists, err := disk.Exists(ctx, "notes/hello.txt")
	if err != nil {
		appLog.Error("Exists 失败", "err", err)
	}
	info, err := disk.Stat(ctx, "notes/hello.txt")
	if err == nil {
		appLog.Info("Stat", "exists", exists, "size", info.Size, "modified", info.LastModified, "content_type", info.ContentType)
	}

	// 同一磁盘内复制、移动、删除（删除不存在返回 nil）
	if err := disk.Copy(ctx, "notes/hello.txt", "notes/hello-copy.txt"); err != nil {
		appLog.Error("Copy 失败", "err", err)
	}
	if err := disk.Move(ctx, "notes/hello-copy.txt", "archive/hello-copy.txt"); err != nil {
		appLog.Error("Move 失败", "err", err)
	}
	if err := disk.Delete(ctx, "notes/hello.txt"); err != nil {
		appLog.Error("Delete 失败", "err", err)
	}

	// 目录
	if err := disk.MakeDirectory(ctx, "notes"); err != nil {
		appLog.Error("MakeDirectory 失败", "err", err)
	}
	for path, err := range disk.Files(ctx, "notes") {
		if err != nil {
			appLog.Error("Files 失败", "err", err)
			break
		}
		appLog.Info("文件", "path", path)
	}
	for path, err := range disk.AllFiles(ctx, "") {
		if err != nil {
			appLog.Error("AllFiles 失败", "err", err)
			break
		}
		appLog.Info("全部文件", "path", path)
	}
	for path, err := range disk.Directories(ctx, "") {
		if err != nil {
			appLog.Error("Directories 失败", "err", err)
			break
		}
		appLog.Info("目录", "path", path)
	}
	if err := disk.DeleteDirectory(ctx, "archive"); err != nil {
		appLog.Error("DeleteDirectory 失败", "err", err)
	}

	// 访问地址：local 需配置 FILESYSTEM_URL，否则返回 ErrUnsupported
	if url, err := disk.URL(ctx, "notes/hello.txt"); err == nil {
		appLog.Info("访问地址", "url", url)
	}

	// 多磁盘：local 的 public 磁盘 + S3 磁盘
	if public, err := fs.Disk("public"); err == nil {
		if err := public.Put(ctx, "avatars/1.png", []byte("png"), filesystem.ContentType("image/png")); err == nil {
			url, err := public.URL(ctx, "avatars/1.png")
			appLog.Info("头像", "url", url, "err", err)
		}
	}

	if s3, err := fs.Disk("s3"); err == nil {
		if err := s3.Put(ctx, "reports/2026.pdf", []byte("pdf"), filesystem.ContentType("application/pdf")); err != nil {
			appLog.Error("S3 上传失败", "err", err)
		}
		url, err := s3.URL(ctx, "reports/2026.pdf")
		appLog.Info("S3 地址", "url", url, "err", err)

		// 预签名临时地址（TTL 1s–7d）
		tmpURL, err := s3.TemporaryURL(ctx, "reports/2026.pdf", 15*time.Minute)
		appLog.Info("S3 临时地址", "url", tmpURL, "err", err)
	}
}
