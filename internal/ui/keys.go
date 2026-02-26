package ui

import "github.com/charmbracelet/bubbles/key"

type keyMap struct {
	Quit      key.Binding
	Up        key.Binding
	Down      key.Binding
	Left      key.Binding
	Right     key.Binding
	Enter     key.Binding
	Logs      key.Binding
	Escape    key.Binding
	Namespace key.Binding
	AllNS     key.Binding
	Kill      key.Binding
	KillPfx   key.Binding
	Yes       key.Binding
	No        key.Binding
	Tab       key.Binding
	Search    key.Binding
	Sort      key.Binding
	Dashboard key.Binding
	Exec      key.Binding
}

var keys = keyMap{
	Quit:      key.NewBinding(key.WithKeys("q", "ctrl+c")),
	Up:        key.NewBinding(key.WithKeys("up", "k")),
	Down:      key.NewBinding(key.WithKeys("down", "j")),
	Left:      key.NewBinding(key.WithKeys("left")),
	Right:     key.NewBinding(key.WithKeys("right")),
	Enter:     key.NewBinding(key.WithKeys("enter")),
	Logs:      key.NewBinding(key.WithKeys("l")),
	Escape:    key.NewBinding(key.WithKeys("esc")),
	Namespace: key.NewBinding(key.WithKeys("n")),
	AllNS:     key.NewBinding(key.WithKeys("a")),
	Kill:      key.NewBinding(key.WithKeys("x")),
	KillPfx:   key.NewBinding(key.WithKeys("X")),
	Yes:       key.NewBinding(key.WithKeys("y")),
	No:        key.NewBinding(key.WithKeys("n")),
	Tab:       key.NewBinding(key.WithKeys("tab")),
	Search:    key.NewBinding(key.WithKeys("/")),
	Sort:      key.NewBinding(key.WithKeys("s")),
	Dashboard: key.NewBinding(key.WithKeys("d")),
	Exec:      key.NewBinding(key.WithKeys("e")),
}
