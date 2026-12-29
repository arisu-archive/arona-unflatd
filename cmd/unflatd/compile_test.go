package unflatd_test

import (
	"maps"
	"os"
	"path/filepath"
	"slices"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Compile fixtures", func() {
	var outputDir string

	BeforeEach(func() {
		var err error
		outputDir, err = os.MkdirTemp("", "unflatd-compile-test-*")
		Expect(err).NotTo(HaveOccurred())
	})

	AfterEach(func() {
		Expect(os.RemoveAll(outputDir)).To(Succeed())
	})

	It("matches the golden schema filenames and exact contents for synthetic compile inputs", func() {
		inputDir := filepath.Join("testdata", "compile", "input")
		wantDir := filepath.Join("testdata", "compile", "want")

		Expect(runDecompileCLI("-i", inputDir, "-o", outputDir)).To(Succeed())

		gotSchemas := readDirSchemas(outputDir)
		wantSchemas := readDirSchemas(wantDir)
		delete(wantSchemas, ".gitattributes")
		Expect(wantSchemas).NotTo(BeEmpty())

		gotNames := slices.Sorted(maps.Keys(gotSchemas))
		wantNames := slices.Sorted(maps.Keys(wantSchemas))
		Expect(gotNames).To(Equal(wantNames))

		for _, name := range wantNames {
			Expect(gotSchemas[name]).To(Equal(wantSchemas[name]), "schema mismatch for %s", name)
		}
	})
})
