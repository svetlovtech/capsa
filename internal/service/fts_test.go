package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Terms keeps a combining mark with its word: in the scripts written with
// vowel signs and tone marks the mark is a character of the word.
func TestTermsKeepMarksInsideWords(t *testing.T) {
	assert.Equal(t, []string{"เก็บข้อมูล", "पुनर्स्थापना", "backup", "コピー"}, Terms("เก็บข้อมูล पुनर्स्थापना backup, コピー!"))
	assert.Equal(t, []string{"create", "backup2"}, Terms("*.create backup2"))
	assert.Empty(t, Terms("a 1 ——"))
}

