package serverpack

import (
	"fmt"
	"strings"

	"surflauncher/internal/vdf"
)

// MergeMapFixes joins two per-map setting files; later ones win. Max velocity is dropped because zones.Import takes care of
// it. Maps that need free hopping get no bhop limit, as auto-bhop is our own setting.
func MergeMapFixes(files ...[]byte) []byte {
	out := &vdf.Node{}
	for _, f := range files {
		root := vdf.Parse(string(f))
		if len(root.Kids) == 0 {
			continue
		}
		for _, m := range root.Kids[0].Kids {
			for _, v := range m.Kids {
				name, value := v.Name, v.Value
				switch name {
				case "sv_maxvelocity":
					continue
				case "sv_autobunnyhopping":
					name, value = "localsurf_bhop_limit", "0"
				}
				to := out.Child(m.Name)
				if to == nil {
					to = &vdf.Node{Name: m.Name}
					out.Kids = append(out.Kids, to)
				}
				if old := to.Child(name); old != nil {
					old.Value = value
				} else {
					to.Kids = append(to.Kids, &vdf.Node{Name: name, Value: value})
				}
			}
		}
	}
	var b strings.Builder
	b.WriteString("\"Map fixes\"\n{\n")
	for _, m := range out.Kids {
		fmt.Fprintf(&b, "\t\"%s\"\n\t{\n", m.Name)
		for _, v := range m.Kids {
			fmt.Fprintf(&b, "\t\t\"%s\" \"%s\"\n", v.Name, v.Value)
		}
		b.WriteString("\t}\n")
	}
	b.WriteString("}\n")
	return []byte(b.String())
}

func Styles(file []byte, n int) []byte {
	root := vdf.Parse(string(file))
	if len(root.Kids) == 0 || len(root.Kids[0].Kids) < n {
		return nil
	}
	var b strings.Builder
	b.WriteString("\"Styles\"\n{\n")
	for _, s := range root.Kids[0].Kids[:n] {
		fmt.Fprintf(&b, "\t\"%s\"\n\t{\n", s.Name)
		for _, v := range s.Kids {
			fmt.Fprintf(&b, "\t\t\"%s\" \"%s\"\n", v.Name, v.Value)
		}
		b.WriteString("\t}\n")
	}
	b.WriteString("}\n")
	return []byte(b.String())
}
