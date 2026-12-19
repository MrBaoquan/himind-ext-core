package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const driveRoot = `C:\`
const gib = 1024 * 1024 * 1024

var getDiskFreeSpace = syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")

type diskVolume struct {
	Total uint64 `json:"total"`
	Free  uint64 `json:"free"`
}
type row struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}
type scanResult struct {
	Groups    []row     `json:"groups"`
	Review    []row     `json:"review"`
	Skipped   int       `json:"skipped"`
	ScannedAt time.Time `json:"scanned_at"`
}

func volume() (diskVolume, error) {
	var total, free uint64
	root, err := syscall.UTF16PtrFromString(driveRoot)
	if err != nil {
		return diskVolume{}, err
	}
	ok, _, err := getDiskFreeSpace.Call(uintptr(unsafe.Pointer(root)), 0, uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&free)))
	if ok == 0 {
		return diskVolume{}, fmt.Errorf("无法读取 C 盘空间: %w", err)
	}
	return diskVolume{Total: total, Free: free}, nil
}

func scan() (scanResult, error) {
	local := os.Getenv("LOCALAPPDATA")
	home, _ := os.UserHomeDir()
	locations := []row{
		{Name: "用户临时文件", Path: filepath.Join(local, "Temp")},
		{Name: "OpenCode 临时工作", Path: filepath.Join(local, "Temp", "opencode")},
		{Name: "HiMind Agent", Path: filepath.Join(local, "HiMindAgent")},
		{Name: "HiMind 构建", Path: filepath.Join(local, "HiMindAgentBuilds")},
		{Name: "HiMind 验收", Path: filepath.Join(home, "HiMindAcceptance")},
		{Name: "NuGet 全局包", Path: filepath.Join(home, ".nuget", "packages")},
	}
	watched := make(map[string]row)
	for _, item := range locations {
		if strings.EqualFold(filepath.VolumeName(item.Path), "C:") {
			watched[strings.ToLower(filepath.Clean(item.Path))] = item
		}
	}
	result := scanResult{Groups: []row{}, Review: []row{}}
	if _, err := sizeTree(driveRoot, 0, watched, &result); err != nil {
		return scanResult{}, err
	}
	descending := func(items []row) {
		sort.SliceStable(items, func(i, j int) bool { return items[i].Bytes > items[j].Bytes })
	}
	descending(result.Groups)
	descending(result.Review)
	result.ScannedAt = time.Now()
	return result, nil
}

func sizeTree(path string, depth int, watched map[string]row, result *scanResult) (int64, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		if depth == 0 {
			return 0, err
		}
		result.Skipped++
		return 0, nil
	}
	var bytes int64
	for _, entry := range entries {
		child := filepath.Join(path, entry.Name())
		info, err := entry.Info()
		if err != nil {
			result.Skipped++
			continue
		}
		data, _ := info.Sys().(*syscall.Win32FileAttributeData)
		if info.Mode()&fs.ModeSymlink != 0 || (data != nil && data.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0) {
			result.Skipped++
			continue
		}
		size := info.Size()
		if entry.IsDir() {
			size, _ = sizeTree(child, depth+1, watched, result)
		}
		if depth == 0 && size >= 128*1024*1024 {
			result.Groups = append(result.Groups, row{Name: entry.Name(), Path: child, Bytes: size})
		}
		bytes += size
	}
	if item, exists := watched[strings.ToLower(path)]; exists && bytes > 0 {
		item.Bytes = bytes
		result.Review = append(result.Review, item)
	}
	return bytes, nil
}
