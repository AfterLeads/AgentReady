package guard

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// words renders the tokens of a command: words as their unquoted value with any substitutions in braces,
// separators and redirections as themselves.
func words(t *testing.T, text string, d Dialect) string {
	t.Helper()
	toks, err := lex(text, d)
	if err != nil {
		t.Fatalf("%s %q: %v", d, text, err)
	}
	var out []string
	for _, k := range toks {
		s := k.val
		if len(k.subs) > 0 {
			s += "{" + strings.Join(k.subs, "|") + "}"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestTheLexerUnquotesAndFindsSubstitutions(t *testing.T) {
	cases := []struct {
		d          Dialect
		text, want string
	}{
		{POSIX, `echo "a \"b\" \$c"`, `echo a "b" $c`},
		{POSIX, `echo "x $(rm -rf /) y"`, `echo x $() y{rm -rf /}`},
		{POSIX, "echo \"`whoami`\"", "echo $(){whoami}"},
		{POSIX, `echo "$(echo ")" 'q')"`, `echo $(){echo ")" 'q'}`},
		{POSIX, `echo $(a $(b) "c)" \))`, `echo $(){a $(b) "c)" \)}`},
		{POSIX, `printf 'it''s'`, `printf its`},
		{POSIX, `$'\x72m' $'r\155' $'a\'b\tc' $'\u0072\q'`, "rm rm a'b\tc r\\q"},
		{POSIX, `tee >(rm x) <(cat y) a>(b)`, `tee $(){rm x} $(){cat y} a$(){b}`},
		{PowerShell, `Write-Host "say ""hi"""`, `Write-Host say "hi"`},
		{PowerShell, "Write-Host \"a`\"b\"", `Write-Host a"b`},
		{PowerShell, `Write-Host "$(Remove-Item x)"`, `Write-Host $(){Remove-Item x}`},
		{PowerShell, "<# a\nb #> Remove-Item x", `Remove-Item x`},
		{PowerShell, `$a="x" $env:B+=1 $c = d`, `$a= x $env:B+= 1 $c = d`},
		{PowerShell, "Write-Host \"$(Get-Item 'a)' \"b)\" `))\"", "Write-Host $(){Get-Item 'a)' \"b)\" `)}"},
		{Cmd, `echo "a $(b)"`, `echo a $(b)`},
		{Cmd, `echo 'not quoted'`, `echo 'not quoted'`},
	}
	for _, c := range cases {
		if got := words(t, c.text, c.d); got != c.want {
			t.Errorf("%s %q:\n got %s\nwant %s", c.d, c.text, got, c.want)
		}
	}
}

func TestTheLexerRefusesWhatItCannotReadWithConfidence(t *testing.T) {
	for _, c := range []struct {
		d    Dialect
		text string
	}{
		{POSIX, `echo "open`},
		{POSIX, `echo 'open`},
		{POSIX, "echo \"`open\""},
		{POSIX, `echo "$(open"`},
		{POSIX, `echo $(a 'b)`},
		{POSIX, `echo $(a "b)`},
		{PowerShell, `Write-Host "open`},
		{PowerShell, `Write-Host "$(a "b)"`},
		{PowerShell, `<# open Remove-Item x`},
		{PowerShell, `Get-Item a<#b#>`},
	} {
		if _, err := lex(c.text, c.d); !errors.Is(err, errUnparsable) {
			t.Errorf("%s %q: want unparsable, got %v", c.d, c.text, err)
		}
	}
}

func TestAWholeSubstitutionIsMarked(t *testing.T) {
	toks, err := lex(`$(curl x) | sh`, POSIX)
	if err != nil {
		t.Fatal(err)
	}
	if !toks[0].whole || !slices.Equal(toks[0].subs, []string{"curl x"}) {
		t.Fatalf("whole substitution: %+v", toks[0])
	}
	toks, _ = lex(`a$(b)`, POSIX)
	if toks[0].whole {
		t.Fatalf("text beside a substitution is not whole: %+v", toks[0])
	}
}
