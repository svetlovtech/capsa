package sdctest

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// LogTo captures the fake's diagnostics, which are at debug: a line that carries a text is written, and
// NoTextInLog's reading finds it. At the handler's default level the buffer would stand empty whatever a
// line carried, and the check would pass on an empty log.
func TestTheFakesLogCarriesItsDebugLines(t *testing.T) {
	h := NewHost(nil)
	buf := &bytes.Buffer{}
	h.LogTo(buf)
	h.logger.Debug("diagnostic", "bundle", "one", "path", BodyMarker)
	log := buf.String()
	require.True(t, strings.Contains(log, "level=DEBUG"), "a debug line is written")
	text, found := textInLog(log)
	require.True(t, found, "a debug line carrying a text is caught by NoTextInLog's reading")
	require.Equal(t, BodyMarker, text)

	buf.Reset()
	h.logger.Debug("identifier", "bundle", "one", "path", "probe/one")
	_, found = textInLog(buf.String())
	require.False(t, found, "identifiers alone are no text")
}
