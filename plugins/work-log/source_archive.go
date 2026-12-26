package main

import "errors"

// Acknowledge only the connector's local source prompt. Never store a host
// receipt or infer the outcome of a commitment, delegation or outgoing reply.
func archiveSource(root, id string) (any, error) {
	unlock, err := lockRoot(root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	file, err := readWorkItems(root)
	if err != nil {
		return nil, err
	}
	if _, exists := file.Feedback.Messages[id]; !exists || id == "" {
		return nil, errors.New("找不到原消息，请刷新来源")
	}
	if file.Feedback.Archived == nil {
		file.Feedback.Archived = map[string]bool{}
	}
	if !file.Feedback.Archived[id] {
		file.Feedback.Archived[id] = true
		if err := writeWorkItems(root, file); err != nil {
			return nil, err
		}
	}
	return map[string]any{"archived": true}, nil
}
