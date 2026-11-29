package chatlog

import "github.com/caelis-labs/caelis-bot/internal/backend/api"

// RepairAssistantLinks restores Markdown from an exact native replay. Earlier
// Bot builds stored only a local link's label. Keep the original IM row, time,
// and receipts; a recent display read cannot add a historical reply.
func (l *Log) RepairAssistantLinks(repairs []api.Item) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.chatLinkRepairs = make(map[string]api.Item, len(repairs))
	for _, repair := range repairs {
		l.chatLinkRepairs[repair.ID] = copyItem(repair)
	}
	l.repairAssistantLinksLocked()
}

func (l *Log) repairAssistantLinksLocked() {
	if len(l.chatLinkRepairs) == 0 {
		return
	}
	legacy := make(map[string]api.Item, len(l.chatLinkRepairs))
	for _, repair := range l.chatLinkRepairs {
		id := api.NativeChatID(repair.ChatOwner, repair.ID)
		if prior, exists := legacy[id]; exists && prior.ID != repair.ID {
			legacy[id] = api.Item{} // Ambiguous legacy identity stays unbound.
		} else {
			legacy[id] = repair
		}
	}
	for n := range l.items {
		item := &l.items[n]
		repair := l.chatLinkRepairs[api.ChatID(item.ChatOwner, item.ID)]
		if repair.ID == "" && item.ChatOwner == "" {
			repair = legacy[item.ID]
		}
		if repair.ID == "" || item.Kind != "assistant" || item.TurnKey != repair.TurnKey ||
			item.Status != "completed" || item.ChatText != "" || (item.Text != repair.Text && item.Text != repair.ChatText) {
			continue
		}
		item.ChatText, item.Links, item.ChatOwner = repair.ChatText, repair.Links, repair.ChatOwner
		l.dirty[key(*item)] = *item
		l.revision++
	}
}
