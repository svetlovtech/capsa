package okf

import "slices"

// requiredFields warns of a concept of a type the manifest names whose frontmatter lacks a field x-capsa-required
// names (CAPSA-W012): one finding on the concept per field, on the line of `type`. The rule reads presence alone —
// the keys of the frontmatter as it decodes, so a field a YAML merge key brings is present and one present with an
// empty value is present — and no value reaches a finding. It runs by LintBundle alone: the manifest is the
// bundle's, and memory_store checks nothing here. A field the list names twice is one finding.
func (l *linter) requiredFields(d *fileDoc, c *Concept) {
	fields, named := l.required[c.Type]
	if !named {
		return
	}
	for i, field := range fields {
		if _, present := d.fm[field]; present || slices.Contains(fields[:i], field) {
			continue
		}
		l.emitf("CAPSA-W012", d.path, d.keyLine("type"), "the bundle's manifest requires %s of a %s concept, and its frontmatter does not carry it (%s in the root index.md)",
			field, c.Type, ManifestRequiredKey)
	}
}
