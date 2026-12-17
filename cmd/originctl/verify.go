// SPDX-FileCopyrightText: 2026 Dinko Korunic <dinko.korunic@gmail.com>
// SPDX-License-Identifier: MIT

package main

import (
	"fmt"
	"io"
	"os"

	"github.com/dkorunic/nightglass/origin"
	"github.com/dkorunic/nightglass/origin/verify"
)

// verifyFiles checks recordings ("-record FILE", NIGHTGLASS_RECORD) and
// prints each check's verdict and its evidence: 0 when none failed, 1 when
// one did or a file could not be read, 2 without files.
func verifyFiles(files []string, out, errOut io.Writer) int {
	if len(files) == 0 {
		fmt.Fprintln(errOut, "originctl: verify needs a recording (originctl -record FILE)")

		return 2
	}
	code := 0
	for _, name := range files {
		f, err := os.Open(name)
		if err != nil {
			fmt.Fprintln(errOut, "originctl:", err)
			code = 1

			continue
		}
		entries, err := origin.ReadTrace(f)
		_ = f.Close()
		if err != nil {
			fmt.Fprintf(errOut, "originctl: %s: %v\n", name, err)
			code = 1

			continue
		}
		if len(files) > 1 {
			fmt.Fprintf(out, "== %s\n", name)
		}
		fs := verify.Check(entries)
		for _, fd := range fs {
			fmt.Fprintf(out, "%-6s %-17s %s\n", fd.Verdict, fd.Check, fd.Summary)
			for _, d := range fd.Detail {
				fmt.Fprintf(out, "       %s\n", d)
			}
		}
		if verify.Failed(fs) {
			code = 1
		}
	}

	return code
}
