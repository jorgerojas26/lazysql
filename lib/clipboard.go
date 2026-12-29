package lib

import "github.com/atotto/clipboard"

type Clipboard struct{}

func NewClipboard() *Clipboard {
	return &Clipboard{}
}

func (c *Clipboard) Write(text string) error {
	return clipboard.WriteAll(text)
}
