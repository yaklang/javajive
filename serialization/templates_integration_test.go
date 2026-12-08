package yserx

import (
	"os"
	"path/filepath"
	"testing"
)

// Optional read-only sweep of the shipped templates, without committing a corpus.
func TestShippedAnnotationTemplates(t *testing.T) {
	base := os.Getenv("JAVAJIVE_GADGET_TESTDATA")
	if base == "" {
		t.Skip("set JAVAJIVE_GADGET_TESTDATA to yaklang's static/gadgets directory")
	}
	for _, pattern := range []string{"transform_*_C3P0.ser", "transform_*_Myfaces*.ser", "transform_*_GWT.ser", "transform_*_Jython.ser"} {
		files, err := filepath.Glob(filepath.Join(base, pattern))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: files=%v err=%v", pattern, files, err)
		}
		for _, file := range files {
			t.Run(filepath.Base(file), func(t *testing.T) {
				raw, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				checkAnnotationRoundTripWithOptions(t, raw, c3p0FixtureOptions())
			})
		}
	}
}
