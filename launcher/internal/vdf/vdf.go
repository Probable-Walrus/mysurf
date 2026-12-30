package vdf

import "strings"

type Node struct {
	Name, Value string
	Kids        []*Node
}

// Child and Text ignore case, as Steam does, and work on a missing Node.
func (n *Node) Child(name string) *Node {
	if n != nil {
		for _, k := range n.Kids {
			if strings.EqualFold(k.Name, name) {
				return k
			}
		}
	}
	return nil
}

func (n *Node) Text(name string) string {
	if k := n.Child(name); k != nil {
		return k.Value
	}
	return ""
}

func (n *Node) All() []*Node {
	if n == nil {
		return nil
	}
	return n.Kids
}

// Parse reads as much as it can; damaged files give what came before the damage.
func Parse(s string) *Node {
	root := &Node{}
	stack, name, have := []*Node{root}, "", false
	for s != "" {
		top := stack[len(stack)-1]
		switch c := s[0]; {
		case strings.HasPrefix(s, "//"):
			if i := strings.IndexByte(s, '\n'); i >= 0 {
				s = s[i:]
			} else {
				s = ""
			}
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			s = s[1:]
		case c == '{':
			k := &Node{Name: name}
			top.Kids, stack, have, s = append(top.Kids, k), append(stack, k), false, s[1:]
		case c == '}':
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			have, s = false, s[1:]
		default:
			var word string
			word, s = token(s)
			if have {
				top.Kids, have = append(top.Kids, &Node{Name: name, Value: word}), false
			} else {
				name, have = word, true
			}
		}
	}
	return root
}

func token(s string) (word, rest string) {
	if s[0] != '"' {
		if i := strings.IndexAny(s, " \t\r\n{}\""); i >= 0 {
			return s[:i], s[i:]
		}
		return s, ""
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch {
		case s[i] == '"':
			return b.String(), s[i+1:]
		case s[i] == '\\' && i+1 < len(s):
			i++
			b.WriteByte(s[i])
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String(), ""
}
