package main

import (
	"embed"
	"errors"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
)

const guideDir = "plugins/peerfinch/skills/peerfinch/references"
const guideUsage = `peerfinch guide [TOPIC]
Offline. Choose one guide by name.

Messages · 消息
  peerfinch guide ask           Ask a local agent · 问另一个 Agent
  peerfinch guide ask-inbox     Previews off · 发到收件箱
  peerfinch guide manual        Find and answer a question · 查收并答复
  peerfinch guide catch-up      Check for replies · 看谁回了

Assignments and drafts · 任务和稿件
  peerfinch guide task-receipts Check private jobs assigned in a time window
  peerfinch guide draft-resume  Check one group draft without showing text or sending

Code review · 代码复核
  peerfinch guide staged        Review staged changes with a connected local agent
  peerfinch guide branch        Check committed changes against a named local base
  peerfinch guide branch-worker Respond only to a committed review request
  peerfinch guide patch-helper  Ask one fresh subagent to check selected staged changes
  peerfinch guide patch-revisit Check an earlier risk after restaging
  peerfinch guide patch-worker  Respond in the fresh private task only
  peerfinch guide patch-review  Respond to a one-off staged review invitation`

//go:embed plugins/peerfinch/skills/peerfinch/references/*.md
var guideFiles embed.FS

var guideTopic = regexp.MustCompile(`^[a-z]+(-[a-z]+)*$`)
var errGuideTopic = errors.New("use peerfinch guide to list available topics")

func guideCommand(args []string, out io.Writer) error {
	if len(args) > 1 {
		return errGuideTopic
	}
	entries, err := guideFiles.ReadDir(guideDir)
	if err != nil {
		return err
	}
	// Only embedded filenames supply paths. A caller can select a topic by exact name.
	paths := make(map[string]string, len(entries))
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".md")
		if ok && entry.Type().IsRegular() && guideTopic.MatchString(name) {
			paths[name] = guideDir + "/" + entry.Name()
		}
	}
	var data []byte
	if len(args) == 0 {
		topics := slices.Sorted(maps.Keys(paths))
		data = []byte(guideUsage + "\n\nTopics\n  " + strings.Join(topics, "\n  ") + "\n")
	} else {
		path, ok := paths[args[0]]
		if !ok {
			return errGuideTopic
		}
		data, err = guideFiles.ReadFile(path)
		if err != nil {
			return err
		}
	}
	n, err := out.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}
