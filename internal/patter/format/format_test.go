package format

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSource(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"empty file", "", ""},
		{"comment only", "--  note  \n", "--  note\n"},

		{"indentation and spacing",
			"on   click\nset x to 1+2*3\n      notify   x&\"!\"\nend click",
			"on click\n  set x to 1 + 2 * 3\n  notify x & \"!\"\nend click\n"},
		{"params and types",
			"function f a,b:number,c : list of {x:text,y:one of [\"a\",-1]}\nreturn a\nend f",
			"function f a, b: number, c: list of {x: text, y: one of [\"a\", -1]}\n  return a\nend f\n"},

		{"one blank line between definitions",
			"on a\nend a\non b\nend b\n\n\n\non c\nend c\n",
			"on a\nend a\n\non b\nend b\n\non c\nend c\n"},
		{"blank lines in bodies collapse to one",
			"on a\n\n  pass\n\n\n\n  pass\n\nend a\n",
			"on a\n  pass\n\n  pass\nend a\n"},

		{"nested blocks",
			"on a\nif x then\nrepeat for each y in ys\nif y then\nexit repeat\nelse if z then\nnext repeat\nelse\npass\nend if\nend repeat\nend if\nend a",
			"on a\n  if x then\n    repeat for each y in ys\n      if y then\n        exit repeat\n      else if z then\n        next repeat\n      else\n        pass\n      end if\n    end repeat\n  end if\nend a\n"},
		{"try and repeat forms",
			"on a\ntry\nrepeat 3 times\nend repeat\nrepeat while n<1\nend repeat\ncatch e\nthrow e\nend try\nend a",
			"on a\n  try\n    repeat 3 times\n    end repeat\n    repeat while n < 1\n    end repeat\n  catch e\n    throw e\n  end try\nend a\n"},

		{"all simple statements",
			"on a\nsend m with 1,k:2 to card \"C\"\ngo to card \"C\"\ngo next\ngo previous\nsave r\ndelete r\nreturn\nf()\nemail.send(to:x)\nend a",
			"on a\n  send m with 1, k: 2 to card \"C\"\n  go to card \"C\"\n  go next\n  go previous\n  save r\n  delete r\n  return\n  f()\n  email.send(to: x)\nend a\n"},

		{"expressions",
			`function f
return [the current record.id, field "A".visible, x is not a number, y is an any, not a or b, -(-z), - -z, (a+b)*c, xs[0], {"two words": 1, ok: 2}]
end f`,
			`function f
  return [the current record.id, field "A".visible, x is not a number, y is an any, not a or b, -(-z), - -z, (a + b) * c, xs[0], {"two words": 1, ok: 2}]
end f
`},
		{"computed part names",
			"on a\nset button named (\"cell-\"&n).label to \"\"\nset text named \"status\" to 1\ngo to card named place\nend a",
			"on a\n  set button named (\"cell-\" & n).label to \"\"\n  set text named \"status\" to 1\n  go to card named place\nend a\n"},
		{"string escapes normalised",
			"function f\nreturn \"a\\\"b\\\\c\\nd\\te\\u{1F600}\\u{7}\"\nend f",
			"function f\n  return \"a\\\"b\\\\c\\nd\\te😀\\u{7}\"\nend f\n"},
		{"data expressions",
			"function f\nreturn [query \"o\" where a is 1 order by b desc,c limit 5 offset 2, sql \"s\" with [1] from \"db\", request delete \"/x\" from \"s\" with {a:1}, ask ai \"q\" with r as one of [\"a\"], ask \"n\", confirm(\"c\"), new record in \"r\"]\nend f",
			"function f\n  return [query \"o\" where a is 1 order by b desc, c limit 5 offset 2, sql \"s\" with [1] from \"db\", request delete \"/x\" from \"s\" with {a: 1}, ask ai \"q\" with r as one of [\"a\"], ask \"n\", confirm(\"c\"), new record in \"r\"]\nend f\n"},

		// Author line breaks are kept, normalised.
		{"multi-line query",
			"on a\nset h to query \"o\"\n      where a is 1\n order by b\n            limit 5\nend a",
			"on a\n  set h to query \"o\"\n    where a is 1\n    order by b\n    limit 5\nend a\n"},
		{"break after to",
			"on a\nset x to\n     1\nend a",
			"on a\n  set x to\n    1\nend a\n"},
		{"break before and",
			"on a\nif a is 1 and\nb is 2 then\nend if\nend a",
			"on a\n  if a is 1\n    and b is 2 then\n  end if\nend a\n"},
		{"break after is",
			"on a\nset x to y is\nz\nend a",
			"on a\n  set x to y is\n    z\nend a\n"},
		{"leading with and as",
			"on a\nset r to request post \"/r\" from \"p\" with\n{a: 1}\nset l to ask ai \"q\"\n with r\nas text\nend a",
			"on a\n  set r to request post \"/r\" from \"p\"\n    with {a: 1}\n  set l to ask ai \"q\"\n    with r\n    as text\nend a\n"},
		{"multi-line list gets one item per line",
			"on a\nset xs to [1,\n2, 3]\nend a",
			"on a\n  set xs to [\n    1,\n    2,\n    3,\n  ]\nend a\n"},
		{"multi-line record and call",
			"on a\nf(a: {x: 1,\ny: 2}, b: 3,\n)\nend a",
			"on a\n  f(\n    a: {\n      x: 1,\n      y: 2,\n    },\n    b: 3,\n  )\nend a\n"},
		{"single-line list loses trailing comma",
			"on a\nset xs to [1, 2,]\nend a",
			"on a\n  set xs to [1, 2]\nend a\n"},

		// Comments.
		{"comments kept in place",
			"-- file header\n\n-- about a\non a -- header\n  -- before\n  pass -- trailing\n\n  -- before end\nend a -- after end\n-- tail\n",
			"-- file header\n\n-- about a\non a -- header\n  -- before\n  pass -- trailing\n\n  -- before end\nend a -- after end\n-- tail\n"},
		{"comments around else and catch",
			"on a\nif x then\npass\n-- before else\nelse -- on else\npass\nend if\ntry\npass\n-- before catch\ncatch e -- on catch\npass\nend try\nend a",
			"on a\n  if x then\n    pass\n    -- before else\n  else -- on else\n    pass\n  end if\n  try\n    pass\n    -- before catch\n  catch e -- on catch\n    pass\n  end try\nend a\n"},
		{"comment inside multi-line expression moves above",
			"on a\nset xs to [ -- the list\n1,\n2]\nend a",
			"on a\n  -- the list\n  set xs to [\n    1,\n    2,\n  ]\nend a\n"},
		{"comment between definitions",
			"on a\nend a\n-- about b\non b\nend b",
			"on a\nend a\n\n-- about b\non b\nend b\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Source([]byte(tt.in))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Errorf("\ngot:\n%s\nwant:\n%s", got, tt.want)
			}
			again, err := Source(got)
			if err != nil {
				t.Fatalf("formatting the output failed: %v", err)
			}
			if string(again) != string(got) {
				t.Errorf("not idempotent:\nfirst:\n%s\nsecond:\n%s", got, again)
			}
		})
	}
}

func TestSyntaxError(t *testing.T) {
	_, err := Source([]byte("on a\n  set x = 1\nend a\n"))
	var se *SyntaxError
	if !errors.As(err, &se) || !strings.Contains(err.Error(), "2:9: unexpected '='") {
		t.Errorf("got %v", err)
	}
}

// TestRepoFilesAreFormatted keeps the examples (scripts and example stacks)
// and fixtures in canonical form.
func TestRepoFilesAreFormatted(t *testing.T) {
	var paths []string
	filepath.WalkDir("../../../examples", func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Ext(path) == ".pat" {
			paths = append(paths, path)
		}
		return err
	})
	if len(paths) < 10 {
		t.Fatalf("found only %d example scripts", len(paths))
	}
	paths = append(paths, "../testdata/refund.pat")
	for _, path := range paths {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Source(src)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if string(got) != string(src) {
			t.Errorf("%s is not formatted; run `elmsley fmt -w %s`\ngot:\n%s", path, path, got)
		}
	}
}
