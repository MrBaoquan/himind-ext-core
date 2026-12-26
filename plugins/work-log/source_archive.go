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
	file, err := readSelected(root, workSelection{ids: []string{id}})
	if err != nil {
		return nil, err
	}
	if _, exists := file.Feedback.Messages[id]; !exists || id == "" {
		return nil, errors.New("找不到原消息，请刷新来源")
	}
	if !file.Feedback.Archived[id] && file.Feedback.Triage[id].State != "dismissed" {
		file.Feedback.setDisposition(id, feedbackDisposition{State: "dismissed"})
		if err := writeWorkItems(root, file); err != nil {
			return nil, err
		}
	}
	return map[string]any{"archived": true}, nil
}
