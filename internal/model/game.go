package model

import (
	"strings"
	"unicode"
)

const JustChattingID = 509658

var specialGameIDs = map[int64]bool{509663: true, 509672: true}

type Game struct {
	ID   int64
	Name string
	Slug string
}

func NewGame(data GameData) Game {
	name := pick(data.DisplayName, data.Name)
	slug := data.Slug
	if slug == "" {
		slug = createSlug(name)
	}
	return Game{ID: int64(data.ID), Name: name, Slug: slug}
}

// IsSpecial is true for categories whose campaigns can be mined on any channel.
func (g Game) IsSpecial() bool { return specialGameIDs[g.ID] }

func isWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Pc, r)
}

func createSlug(name string) string {
	var b strings.Builder
	inGap := false
	for _, r := range strings.ReplaceAll(strings.ToLower(name), "'", "") {
		if isWordRune(r) {
			b.WriteRune(r)
			inGap = false
		} else if !inGap {
			b.WriteByte('-')
			inGap = true
		}
	}
	return strings.Trim(b.String(), "-")
}
