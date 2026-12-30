package main

import "testing"

func TestGroupDeliveryTaskOriginals(t *testing.T) {
	f := startGroupDelivery(t)
	w, r := f.worker, f.reader
	deliver(t, historyLink(t, w, r, false))
	in := f.completion()
	done := offerChange(t, w, GroupInput{Action: "task", Group: f.job.ID, Task: &in})
	syncTaskCopies(t, w, r)
	for _, p := range []*Profile{w, r} {
		if p == r {
			t.Setenv("CODEX_THREAD_ID", groupDeliveryReaderThread)
		}
		g, err := p.findGroup(f.job.ID)
		must(t, err)
		events, err := p.visibleGroupEvents(g)
		must(t, err)
		for _, e := range events {
			if e.postID() != f.job.TaskID && e.postID() != done.PostID {
				continue
			}
			t.Run(p.self.Name+"_"+e.Header.Task.Op, func(t *testing.T) {
				folder, id := e.primaryCopy()
				editGroupDeliveryCopy(t, p.file(folder, id), func(m *Entry) { m.Digest = "" })
				s, hits := f.lookup(t, p)
				if s.State != "completed" || s.Delivery != nil || len(hits) != 0 {
					t.Fatal("unverified original selected")
				}
			})
		}
		for _, field := range []string{"id", "text"} {
			s, err := p.taskStatus(g, f.job.TaskID)
			must(t, err)
			if field == "id" {
				s.Summary.ID = randomID()
			} else {
				s.Summary.Text += " stale"
			}
			must(t, p.showGroupFile(g, &s))
			if s.Delivery != nil || s.DeliveryNotice == "" {
				t.Fatal(p.self.Name, "matched a stale completion", field)
			}
		}
		if s, hits := f.lookup(t, p); s.Delivery == nil || len(hits) != 1 || hits[0].PostID != s.Delivery.PostID {
			t.Fatal("lost a verified original")
		}
	}
}
