package bot

import "github.com/caelis-labs/caelis-bot/internal/replyroute"

func (r *Runtime) ConfigureReplyRoutes(routes *replyroute.Store) {
	r.step.Lock()
	defer r.step.Unlock()
	r.replyRoutes = routes
}
