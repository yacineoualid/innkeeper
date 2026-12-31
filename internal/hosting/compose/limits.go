// SPDX-License-Identifier: AGPL-3.0-only

package compose

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/compose-spec/compose-go/v2/template"

	"github.com/yacineoualid/innkeeper/internal/hosting/container"
)

// Limits on the work that a file may ask for. Its text is short, but an
// alias repeats what it names, a variable's value may be long, and a range
// of ports is one entry each. The library takes time that grows with the
// square of a text's variables, so a file could keep a processor busy for
// minutes.
const (
	// maxNodes is how many values a file may have, and maxText how much
	// text, in bytes, with aliases written out.
	maxNodes = 10_000
	maxText  = 1 << 20
	// maxPorts is how many ports a file may name, before the limit on what
	// an app may have is checked.
	maxPorts = 1000
	// maxVariables is how many variables all texts may have together, and maxPortVariables
	// one entry of ports: it needs one for each address, port and end of a range.
	maxVariables     = 20_000
	maxPortVariables = 16
	// maxSubstitution bounds the work of filling in variables: the length of
	// each text times its variables. maxFilled is how much text they may
	// bring.
	maxSubstitution = 32 << 20
	maxFilled       = 1 << 20
)

// budget counts the work of filling in variables.
type budget struct {
	work, text, variables int
	over                  bool
}

func (b *budget) spent() bool { return b.over }

// substitution counts a text whose variables are to be filled in, and
// reports whether the budget allows it.
func (b *budget) substitution(text string) bool {
	b.work += len(text) * (1 + strings.Count(text, "${"))
	b.variables += strings.Count(text, "$")
	b.over = b.over || b.work > maxSubstitution || b.variables > maxVariables
	return !b.over
}

// filled counts a value that was filled in.
func (b *budget) filled(n int) bool {
	b.text += n
	b.over = b.over || b.text > maxFilled
	return !b.over
}

// measure checks the file's size with its aliases written out, and its
// ranges of ports, before the library reads it. It returns why the file is
// refused, or "". A file it cannot parse is left for the library, which
// says why.
func (r *reader) measure() string {
	m := measurer{sizes: map[*yaml.Node]size{}, open: map[*yaml.Node]bool{}}
	dec := yaml.NewDecoder(strings.NewReader(r.in.File))
	for {
		var doc yaml.Node
		if err := dec.Decode(&doc); err != nil {
			break
		}
		s := m.measure(&doc)
		m.total = m.total.add(s)
		if m.loop {
			return "an alias in the file contains itself"
		}
		if m.total.nodes > maxNodes || m.total.text > maxText {
			return "the file is too large once its aliases are written out"
		}
		r.names(&doc)
		if !r.countPorts(&doc, &m.ports) {
			return fmt.Sprintf("the file names too many ports: an app may have %d", container.MaxPorts)
		}
	}
	return ""
}

type size struct{ nodes, text int }

// add adds two sizes, which stay far below an int's limit: a measured node
// is at most the limits plus the file itself.
func (a size) add(b size) size {
	return size{min(a.nodes+b.nodes, maxNodes+1), min(a.text+b.text, maxText+1)}
}

type measurer struct {
	sizes map[*yaml.Node]size
	open  map[*yaml.Node]bool
	total size
	ports int
	loop  bool
}

// measure returns a node's size with its aliases written out. Each node is
// measured once.
func (m *measurer) measure(n *yaml.Node) size {
	if n == nil || m.loop {
		return size{}
	}
	if s, ok := m.sizes[n]; ok {
		return s
	}
	if m.open[n] {
		m.loop = true
		return size{}
	}
	m.open[n] = true
	defer delete(m.open, n)
	s := size{nodes: 1, text: len(n.Value)}
	if n.Kind == yaml.AliasNode {
		s = s.add(m.measure(n.Alias))
	}
	for _, c := range n.Content {
		s = s.add(m.measure(c))
	}
	m.sizes[n] = s
	return s
}

// names keeps the names of a document's services.
func (r *reader) names(doc *yaml.Node) {
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return
	}
	top := doc.Content[0]
	for i := 0; i+1 < len(top.Content); i += 2 {
		if services := top.Content[i+1]; top.Content[i].Value == "services" && services.Kind == yaml.MappingNode {
			for j := 0; j < len(services.Content); j += 2 {
				r.services = append(r.services, services.Content[j].Value)
			}
		}
	}
}

var rangeRE = regexp.MustCompile(`(\d+)-(\d+)`)

// countPorts counts the ports of every list named ports or expose in a
// document, and reports whether they are few enough to read. The document
// has at most maxNodes nodes, aliases included.
func (r *reader) countPorts(n *yaml.Node, total *int) bool {
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, list := n.Content[i], n.Content[i+1]
			if key.Value != "ports" && key.Value != "expose" {
				continue
			}
			if list.Kind == yaml.AliasNode {
				list = list.Alias
			}
			for _, entry := range list.Content {
				if entry.Kind == yaml.AliasNode {
					entry = entry.Alias
				}
				*total += r.portsIn(entry.Value)
				if *total > maxPorts {
					return false
				}
			}
		}
	}
	for _, c := range n.Content {
		if !r.countPorts(c, total) {
			return false
		}
	}
	return n.Kind != yaml.AliasNode || r.countPorts(n.Alias, total)
}

// portsIn is how many ports an entry such as "8000-8010:80" may name.
func (r *reader) portsIn(entry string) int {
	if strings.Contains(entry, "$") {
		if len(entry) > 1024 || strings.Count(entry, "$") > maxPortVariables {
			return maxPorts + 1
		}
		// No port is that long.
		short := func(name string) (string, bool) {
			v, ok := r.value(name)
			return v[:min(len(v), 32)], ok
		}
		if filled, err := template.SubstituteWithOptions(entry, short, template.WithoutLogging); err == nil {
			entry = filled
		}
	}
	count := 1
	for _, m := range rangeRE.FindAllStringSubmatch(entry, -1) {
		from, err1 := strconv.Atoi(m[1])
		to, err2 := strconv.Atoi(m[2])
		if err1 != nil || err2 != nil {
			return maxPorts + 1
		}
		count = max(count, to-from+1)
	}
	return count
}
