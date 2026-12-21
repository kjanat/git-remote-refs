package gitremoterefs

import "net/http"

// NewClient borrows this runtime. Closing the client leaves the runtime and
// other clients usable. The caller retains ownership of httpClient.
func (r *Runtime) NewClient(httpClient *http.Client, options ClientOptions) (*Client, error) {
	if r.closed.Load() {
		return nil, errClosed
	}
	c, err := newClient(httpClient, options)
	if err != nil {
		return nil, err
	}
	c.runtime = r
	return c, nil
}
