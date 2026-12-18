package livecore

// AdmitNative is for trusted in-process callers only. Never decode Request from a browser.
func (g *Gateway) AdmitNative(r Request) (string, error) { return g.issue(r) }
func (g *Gateway) EndNative(k Key) error {
	return g.retire(Request{Lesson: k.Lesson, Epoch: k.Epoch}, true)
}
