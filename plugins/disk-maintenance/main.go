package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/MrBaoquan/himind-extensions/sdk/jsonrpc"
)

const prefix = "disk.maintenance."

var validPlan = regexp.MustCompile(`^[a-f0-9]{64}$`)

type input struct {
	Groups    []string `json:"groups"`
	AsOf      int64    `json:"as_of"`
	PlanID    string   `json:"plan_id"`
	Confirmed bool     `json:"confirmed"`
}

func main() {
	if err := jsonrpc.Serve(os.Stdin, os.Stdout, handle); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
}

func handle(request jsonrpc.Request) (any, *jsonrpc.Error) {
	var in input
	if err := jsonrpc.DecodeParams(request, &in); err != nil {
		return nil, err
	}
	var result any
	var err error
	switch request.Method {
	case prefix + "volume":
		result, err = volume()
	case prefix + "scan":
		result, err = scan()
	case prefix + "preview":
		result, err = cleanup(in, false)
	case prefix + "delete":
		result, err = cleanup(in, true)
	default:
		return nil, &jsonrpc.Error{Code: -32601, Message: "未知磁盘空间操作"}
	}
	if err != nil {
		return nil, &jsonrpc.Error{Code: -32000, Message: err.Error()}
	}
	return result, nil
}

func cleanup(in input, apply bool) (json.RawMessage, error) {
	seen := make(map[string]bool)
	for _, group := range in.Groups {
		if seen[group] || (group != "directx" && group != "nvidia" && group != "tool-temp") {
			return nil, errors.New("清理类别无效")
		}
		seen[group] = true
	}
	if apply && (!in.Confirmed || len(in.Groups) == 0 || in.AsOf < 1 || !validPlan.MatchString(in.PlanID)) {
		return nil, errors.New("请先核对清理预览并确认")
	}
	shell, err := exec.LookPath("pwsh.exe")
	if err != nil {
		return nil, errors.New("找不到 PowerShell 7。请安装并重新启动 HiMind Agent。")
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	worker := filepath.Join(filepath.Dir(filepath.Dir(exe)), "worker.ps1")
	args := []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-File", worker}
	if len(in.Groups) != 0 {
		args = append(args, "-Groups", strings.Join(in.Groups, ","))
	}
	if apply {
		args = append(args, "-Apply", "-AsOf", strconv.FormatInt(in.AsOf, 10), "-PlanID", in.PlanID)
	}

	cmd := exec.Command(shell, args...)
	data, err := cmd.Output()
	if err != nil {
		var failure *exec.ExitError
		if errors.As(err, &failure) && len(failure.Stderr) > 0 {
			message := string(failure.Stderr)
			if strings.Contains(message, "DISK_PLAN_CHANGED") {
				return nil, errors.New("候选文件有变化或清单已过期，请重新预览。")
			}
			if strings.Contains(message, "DISK_SCOPE_UNAVAILABLE") {
				return nil, errors.New("当前用户的本地应用目录无法在 C 盘安全访问。")
			}
		}
		return nil, fmt.Errorf("无法完成缓存操作（%w）", err)
	}
	if !json.Valid(data) {
		return nil, errors.New("缓存操作返回了无效数据")
	}
	return json.RawMessage(data), nil
}
