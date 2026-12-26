// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"errors"

	"github.com/yacineoualid/innkeeper/internal/agent/webmail"
	"github.com/yacineoualid/innkeeper/internal/agent/webstack"
	"github.com/yacineoualid/innkeeper/internal/hosting/post"
	"github.com/yacineoualid/innkeeper/internal/hosting/site"
)

// webmails are the projects whose domains have webmail, as Apache serves it and as it is
// installed (ADR-0039). One that is held, as it is being put back, has none that runs, and
// keeps its files. install is false while the server is to have no webmail but has domains
// with mail: what people have in it stays then, too. shut are the names of the suspended
// projects' webmail, where people read that it is not available.
func (s *sites) webmails() (run []webstack.Webmail, all []webmail.Project, install bool, shut []string) {
	if s.objects == nil {
		return nil, nil, false, nil
	}
	wanted := false
	for _, o := range s.objects(post.ServerKind) {
		wanted = wanted || !o.GetDeleted() && o.GetMailServer().GetWebmail()
	}
	taken := map[string]bool{}
	for _, o := range s.objects(site.Kind) {
		for _, d := range o.GetSite().GetDomains() {
			taken[d.GetName()] = taken[d.GetName()] || !o.GetDeleted()
		}
	}
	resting, suspended := restingAccounts(s.objects), suspendedAccounts(s.objects)
	at := map[string]int{}
	hosts := map[string]int{}
	for _, o := range s.objects(post.DomainKind) {
		d, err := mailDomain(o)
		if err != nil || o.GetDeleted() {
			continue
		}
		i, ok := at[d.Account]
		if !ok {
			i = len(all)
			at[d.Account] = i
			all = append(all, webmail.Project{Account: d.Account, UID: d.UID, Boxes: map[string]string{}})
		}
		for _, b := range d.Boxes {
			all[i].Boxes[b.Name+"@"+d.Name] = b.ID
		}
		host := post.WebmailHost(d.Name)
		if wanted && !taken[host] && suspended[d.Account] {
			shut = append(shut, host)
		}
		if !wanted || taken[host] || resting[d.Account] {
			continue
		}
		j, ok := hosts[d.Account]
		if !ok {
			j = len(run)
			hosts[d.Account] = j
			run = append(run, webstack.Webmail{Account: d.Account, UID: d.UID, PHP: site.DefaultPHPVersion})
		}
		run[j].Hosts = append(run[j].Hosts, host)
	}
	return run, all, wanted || len(all) == 0, shut
}

// serveMail brings the names that go with mail to the web server and to the edge: webmail,
// and the settings for mail programs. Mail works without them, as on a server without an
// edge.
func (s *sites) serveMail(ctx context.Context) *Result {
	noWebmail, err := s.syncAll(ctx)
	if r := s.publish(ctx); r != nil && r.Reason != "EdgeNotRunning" {
		return r
	}
	if err := errors.Join(noWebmail, err); err != nil {
		r := degraded("Webmail", "there is no webmail: "+err.Error())
		return &r
	}
	return nil
}
