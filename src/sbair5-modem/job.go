// SPDX-License-Identifier: MIT
// Copyright (c) 2026 soralis0912

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// Async detached background job runner for long-running operations (ES9+ download, modem reset).

type jobState struct {
	State   string   `json:"state"` // running / done / error
	Step    string   `json:"step"`
	Message string   `json:"message,omitempty"`
	Started string   `json:"started,omitempty"`
	Stages  []string `json:"stages,omitempty"`
}

type job struct {
	name  string
	state jobState
}

func jobPath(name string) string { return "/tmp/sbair5-" + name + ".json" }

func newJob(name string) *job {
	return &job{
		name: name,
		state: jobState{
			State:   "running",
			Step:    "起動",
			Started: time.Now().Format(time.RFC3339),
		},
	}
}

func (j *job) write() {
	b, err := json.Marshal(j.state)
	if err != nil {
		return
	}
	tmp := jobPath(j.name) + ".tmp"
	if os.WriteFile(tmp, b, 0644) == nil {
		_ = os.Rename(tmp, jobPath(j.name))
	}
}

func (j *job) step(s string) {
	j.state.Step = s
	j.write()
}

func (j *job) fail(step, msg string) int {
	j.state.State, j.state.Step, j.state.Message = "error", step, msg
	j.write()
	return 1
}

func (j *job) done(step, msg string) int {
	j.state.State, j.state.Step, j.state.Message = "done", step, msg
	j.write()
	return 0
}

func readJob(name string) map[string]any {
	b, err := os.ReadFile(jobPath(name))
	if err != nil {
		return map[string]any{"state": "idle"}
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return map[string]any{"state": "idle"}
	}
	return m
}

func startJob(name string, args ...string) map[string]any {
	if cur := readJob(name); cur["state"] == "running" {
		return map[string]any{"error": "すでに実行中です", "state": "running"}
	}
	self, err := os.Executable()
	if err != nil {
		return map[string]any{"error": fmt.Sprintf("実行ファイルを取得できません: %v", err)}
	}

	j := newJob(name)
	j.write()

	argv := append([]string{name + "-worker"}, args...)
	cmd := exec.Command(self, argv...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	if err := cmd.Start(); err != nil {
		j.fail("起動", err.Error())
		return map[string]any{"error": fmt.Sprintf("ワーカーを起動できません: %v", err)}
	}
	go func() { _ = cmd.Wait() }()

	return map[string]any{"result": "started"}
}
