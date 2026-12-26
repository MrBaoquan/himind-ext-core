package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func resultFile(path string) (string, error) {
	path = strings.TrimSpace(path)
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\r\n\x00") {
		return "", errors.New("请选择本机成果文件或输入完整路径")
	}
	path = filepath.Clean(path)
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("找不到成果文件，请核对路径")
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".docx", ".pptx", ".xlsx", ".pdf", ".mp4", ".mov", ".webm", ".jpg", ".jpeg", ".png", ".txt", ".md", ".zip":
		return path, nil
	default:
		return "", errors.New("此文件格式暂不支持关联")
	}
}

func openWorkItemResult(in input) (any, error) {
	root, err := logRoot(in.LogRoot)
	if err != nil {
		return nil, err
	}
	file, err := readSelected(root, workSelection{})
	if err != nil {
		return nil, err
	}
	for _, item := range file.Items {
		if item.ID == in.WorkItemID && slices.Contains(item.ResultPaths, in.ResultPath) {
			path, err := resultFile(in.ResultPath)
			if err != nil {
				return nil, err
			}
			if err := openResultFile(path); err != nil {
				return nil, err
			}
			return map[string]any{"opened": true}, nil
		}
	}
	return nil, errors.New("此文件未关联到当前工作项")
}
