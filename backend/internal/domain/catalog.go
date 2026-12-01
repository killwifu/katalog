// Package domain defines rules shared by catalog workflows.
package domain

const (
	MinAlbumPassword = 4
	MaxAlbumPassword = 64

	PlanFree = "free"

	PhotoUploading  = "uploading"
	PhotoProcessing = "processing"
	PhotoReady      = "ready"
	PhotoFailed     = "failed"
	PhotoBlocked    = "blocked"
)
