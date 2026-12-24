package main

import (
	"errors"
	"slices"
	"strings"
)

// Only the roster identity travels with a post. Each reader chooses its own
// display label, and always gets the handle to disambiguate repeated names.
type GroupMentionView struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	Self        bool   `json:"self,omitempty"`
}

var errGroupMention = errors.New("mention distinct current members other than yourself. Use their @handles from group show if names are ambiguous")

// Addresses in the body are ordinary text. Mention metadata never changes
// the recipients, their permissions or whether another agent should act.
func (p *Profile) resolveGroupMentions(g *groupState, queries []string) ([]groupMember, error) {
	if len(queries) >= maxGroupMembers {
		return nil, errGroupMention
	}
	var tags []groupMember
	for _, query := range queries {
		// A leading @ on an exact roster handle is unambiguous. Otherwise
		// let the same private name resolver used by direct sends handle
		// forms like @编辑 and @老王/文稿. Never put that query on the wire.
		if label, ok := strings.CutPrefix(query, "@"); ok {
			if strings.HasPrefix(label, "@") {
				return nil, errGroupMention
			}
			if !slices.ContainsFunc(g.active, func(m groupMember) bool { return m.Name == label }) {
				query = label
			}
		}
		name, pin, err := p.resolveTarget(query)
		if err != nil || name == p.self.Name {
			return nil, errGroupMention
		}
		i := slices.IndexFunc(g.active, func(m groupMember) bool {
			return m.Name == name && (pin == "" || m.Pin == pin)
		})
		if i < 0 || slices.Contains(tags, g.active[i]) {
			return nil, errGroupMention
		}
		tags = append(tags, g.active[i])
	}
	return tags, nil
}

func (p *Profile) groupMentionViews(tags []groupMember, book aliasBook) []GroupMentionView {
	var views []GroupMentionView
	for _, m := range tags {
		v := GroupMentionView{Name: m.Name}
		if m.Name == p.self.Name && m.Pin == hash(p.card().Key) {
			v.Self, v.DisplayName = true, p.selfAlias()
		} else {
			v.DisplayName = p.peerNames(book, m.Name, m.Pin).DisplayName
		}
		views = append(views, v)
	}
	return views
}
