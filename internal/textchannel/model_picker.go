package textchannel

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/caelis-labs/caelis-bot/internal/backend/api"
)

// Each page is a short-lived selection capability for one paired owner.
// No draft survives restart. Consume the confirmation before calling the
// desktop settings path, including when the save result is uncertain.
type ModelPicker struct {
	mu    sync.Mutex
	draft *modelDraft
}
type modelDraft struct {
	owner    string
	deadline time.Time
	original ResidentSelection
	catalog  []api.ModelOption
	selected api.WorkExecutionSettings
	options  map[string]modelAction
}
type modelAction struct {
	step  string
	index int
}
type ModelButton struct{ Code, Label string }
type ModelView struct {
	Text    string
	Buttons []ModelButton
}

const StaleModel = "选择已失效，请重新发送 /model。"
const unavailableModel = "暂时无法读取主 Bot 的模型，请稍后再试。"

func (p *ModelPicker) Open(ctx context.Context, r ResidentControls, owner string) ModelView {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.draft = nil
	if owner == "" || r.Current == nil || r.Models == nil || r.Apply == nil {
		return ModelView{Text: unavailableModel}
	}
	work, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	current, err := r.Current(work)
	if err != nil || current.Runtime == "" || current.Execution.Model == "" {
		return ModelView{Text: unavailableModel}
	}
	models, err := r.Models(work, current.Runtime)
	if err != nil || len(models) == 0 {
		return ModelView{Text: unavailableModel}
	}
	catalog := slices.Clone(models)
	seen := map[string]bool{}
	for i, m := range catalog {
		if !readableOption(m.Model) || seen[m.Model] || len(m.Model) > 256 || len(m.Efforts) > 88 || len(m.ServiceTiers) > 87 {
			return ModelView{Text: unavailableModel}
		}
		seen[m.Model] = true
		catalog[i].Efforts = slices.Clone(m.Efforts)
		catalog[i].ServiceTiers = slices.Clone(m.ServiceTiers)
	}
	p.draft = &modelDraft{owner: owner, deadline: time.Now().Add(10 * time.Minute), original: current, catalog: catalog}
	return p.draft.page("models", 0)
}

func (p *ModelPicker) Choose(ctx context.Context, r ResidentControls, owner, code string) ModelView {
	p.mu.Lock()
	defer p.mu.Unlock()
	d := p.draft
	if d == nil || d.owner != owner || !time.Now().Before(d.deadline) {
		return ModelView{Text: StaleModel}
	}
	action, ok := d.options[code]
	if !ok {
		return ModelView{Text: StaleModel}
	}
	switch action.step {
	case "cancel":
		p.draft = nil
		return ModelView{Text: "已取消，未更改模型。"}
	case "confirm":
		p.draft = nil
		work, cancel := context.WithTimeout(ctx, 35*time.Second)
		defer cancel()
		current, err := r.Current(work)
		if err != nil || current != d.original || api.ValidateWorkExecution(d.selected, d.catalog) != nil {
			return ModelView{Text: StaleModel}
		}
		if err := r.Apply(work, d.original, d.selected); err != nil {
			return ModelView{Text: "模型变更未确认，请用 /status 核对。"}
		}
		return ModelView{Text: "主 Bot 已设置为 " + modelText(d.selected) + "。"}
	}
	return d.page(action.step, action.index)
}

func (d *modelDraft) page(step string, index int) ModelView {
	var view ModelView
	d.options = map[string]modelAction{}
	prefix := strings.ToLower(rand.Text()[:7])
	add := func(label, step string, index int) {
		code := prefix + fmt.Sprint(len(view.Buttons)+1)
		d.options[code] = modelAction{step, index}
		view.Buttons = append(view.Buttons, ModelButton{code, label})
	}
	if step == "models" {
		view.Text = "当前主 Bot · " + modelText(d.original.Execution) + "\n选择模型"
		const size = 6
		for i := index; i < min(index+size, len(d.catalog)); i++ {
			m := d.catalog[i]
			name := m.Model
			if m.Name != "" && m.Name != m.Model && readableOption(m.Name) && len(m.Name) <= 80 {
				name = m.Name + " · " + m.Model
			}
			add(name, "model", i)
		}
		if index > 0 {
			add("上一页", "models", index-size)
		}
		if index+size < len(d.catalog) {
			add("下一页", "models", index+size)
		}
	} else {
		if step == "model" {
			d.selected = api.WorkExecutionSettings{Model: d.catalog[index].Model}
		}
		m := d.catalog[slices.IndexFunc(d.catalog, func(m api.ModelOption) bool { return m.Model == d.selected.Model })]
		switch step {
		case "effort":
			d.selected.Effort = m.Efforts[index]
		case "speed":
			d.selected.ServiceTier = ""
			if index >= 0 {
				d.selected.ServiceTier = m.ServiceTiers[index].ID
			}
		}
		view.Text = "主 Bot · " + modelText(d.selected)
		switch {
		case step == "model" && len(m.Efforts) > 0:
			view.Text += "\n选择推理强度"
			for i, effort := range m.Efforts {
				if readableOption(effort) && len(effort) <= 64 {
					add(effort, "effort", i)
				}
			}
		case step != "speed" && len(m.ServiceTiers) > 0:
			view.Text += "\n选择速度"
			add("默认速度", "speed", -1)
			for i, tier := range m.ServiceTiers {
				name := tier.ID
				switch tier.ID {
				case "fast":
					name = "Fast"
				case "priority":
					name = "Fast · priority"
				case "ultrafast":
					name = "UltraFast"
				default:
					if readableOption(tier.Name) && len(tier.Name) <= 80 && tier.Name != tier.ID {
						name = tier.Name + " · " + tier.ID
					}
				}
				if readableOption(tier.ID) && len(tier.ID) <= 64 {
					add(name, "speed", i)
				}
			}
		default:
			if len(m.ServiceTiers) > 0 && (d.selected.ServiceTier == "default" || d.selected.ServiceTier == "standard") {
				view.Text += " · " + d.selected.ServiceTier
			}
			if len(m.ServiceTiers) > 0 && d.selected.ServiceTier == "" {
				view.Text += " · 默认速度"
			}
			add("确认更改", "confirm", 0)
		}
	}
	add("取消", "cancel", 0)
	return view
}

func (v ModelView) PlainText() string {
	if len(v.Buttons) == 0 {
		return v.Text
	}
	lines := []string{v.Text + "（发送 /model 加选项码）"}
	for _, button := range v.Buttons {
		lines = append(lines, button.Code+" "+button.Label)
	}
	return strings.Join(lines, "\n")
}
