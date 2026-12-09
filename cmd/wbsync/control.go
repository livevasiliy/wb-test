package main

import (
	"wbsync/internal/status"
	"wbsync/internal/syncer"
)

// controller connects the UI (pause and resume) to the running sync loop.
type controller struct {
	sy *syncer.Syncer
	st *status.Store
}

func (c *controller) Pause() {
	c.sy.Pause()
	c.st.SetPaused(true)
}

func (c *controller) Resume() {
	c.sy.Resume()
	c.st.SetPaused(false)
}

func (c *controller) Paused() bool { return c.sy.Paused() }
