package javaclassparser

// fixOrig14RemainderReconstructs applies shape-based reconstructs for the
// leftover original-14 tree sites.=1.
func fixOrig14RemainderReconstructs(body string) string {

	body = fixIntBareIf(body)
	body = fixBoolOrAccumulator(body)
	// Exception alternatives belong to the original handler table. A Class[]
	// argument or a reflection-like method name cannot establish a throws clause.
	body = fixObjectGetKeyAssignedToInt(body)
	// Checked calls and retries retain the original structured handler domain.
	// A method name or a nearby source-text window cannot authorize a catch.
	body = fixEmptySyncInTrailingElse(body)
	return body
}
