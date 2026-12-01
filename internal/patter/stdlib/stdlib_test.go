package stdlib

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/richardwooding/elmsley/internal/patter/interp"
	"github.com/richardwooding/elmsley/internal/patter/parser"
	"github.com/richardwooding/elmsley/internal/stack"
)

type fakeMailer struct {
	sent []Message
	err  error
}

func (f *fakeMailer) Send(_ context.Context, m Message) error {
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, m)
	return nil
}

// helpers are functions test expressions may call.
const helpers = `
function shuffleKeepsOriginal
  set xs to ["a", "b", "c", "d", "e"]
  set ys to random.shuffle(xs)
  return [xs, ys]
end shuffleKeepsOriginal
`

// testTemplates are the email templates eval's scripts can send.
func testTemplates(name string) *stack.Email {
	return map[string]*stack.Email{
		"overdue": {Name: "overdue", Subject: "{{item.name}} is {{ days }} days late",
			Body: "Hi {{borrower}},\n\nPlease bring back the {{item.name}} (due {{due}}).{{note}}"},
		"plain": {Name: "plain", Subject: "Hello", Body: "No placeholders."},
	}[name]
}

// eval runs `return expr` in a function and renders the result, or the error.
func eval(t *testing.T, expr string, m Mailer) string {
	t.Helper()
	src := "function f\n  return " + expr + "\nend f\n" + helpers
	file, errs := parser.ParseFile([]byte(src))
	if len(errs) > 0 {
		t.Fatalf("parse %q: %v", expr, errs)
	}
	now := time.Date(2026, 11, 28, 9, 30, 5, 0, time.Local)
	ip := interp.New(interp.Options{Modules: Modules(m, testTemplates), Now: func() time.Time { return now }})
	v, err := ip.Call(context.Background(), []*interp.Script{interp.NewScript("t.pat", file)}, "f")
	if err != nil {
		_, msg, _ := strings.Cut(err.Error(), ": ") // drop the position
		return "error: " + msg
	}
	if s, ok := v.(interp.Text); ok {
		return fmt.Sprintf("%q", string(s))
	}
	return interp.FormatText(v)
}

func TestFunctions(t *testing.T) {
	tests := []struct{ expr, want string }{
		// text
		{`text.upper("héllo")`, `"HÉLLO"`},
		{`text.lower("ABC")`, `"abc"`},
		{`text.trim("  a b  ")`, `"a b"`},
		{`text.trim(empty)`, `""`},
		{`text.split("a,b,,c", ",")`, `["a","b","","c"]`},
		{`text.split("héllo", "")`, `["h","é","l","l","o"]`},
		{`text.split("", ",")`, `[]`},
		{`text.join(["a", 1, true], ", ")`, `"a, 1, true"`},
		{`text.join(empty, ", ")`, `""`},
		{`text.replace("a-b-c", "-", "+")`, `"a+b+c"`},
		{`text.startsWith("Refund 12", "Refund")`, `true`},
		{`text.endsWith("report.pdf", ".PDF")`, `false`},
		{`text.upper(1)`, `error: text.upper: the argument must be text, got number`},
		{`text.replace("a", "", "b")`, `error: text.replace: the text to replace must not be empty`},
		{`text.join("a", ",")`, `error: text.join: the first argument must be a list, got text`},
		{`text.upper("a", "b")`, `error: text.upper: takes 1 argument(s), got 2`},
		{`text.upper(s: "a")`, `error: text.upper: takes no named arguments`},
		{`text.nope("a")`, `error: text has no function "nope"`},

		// date
		{`date.addDays(the date, 3)`, `2026-12-01`},
		{`date.addDays(the date, -28)`, `2026-10-31`},
		{`date.addMonths(date.parse("2026-01-31"), 1)`, `2026-02-28`},
		{`date.addMonths(date.parse("2024-01-31"), 1)`, `2024-02-29`},
		{`date.addMonths(date.parse("2026-03-15"), -14)`, `2025-01-15`},
		{`date.daysBetween(the date, date.parse("2026-12-25"))`, `27`},
		{`date.daysBetween(date.parse("2026-12-25"), the date)`, `-27`},
		{`date.daysBetween(the time, the date)`, `0`},
		{`date.format(the time, "dddd D MMMM YYYY, HH:mm:ss")`, `"Saturday 28 November 2026, 09:30:05"`},
		{`date.format(the date, "ddd DD/MM/YY")`, `"Sat 28/11/26"`},
		{`date.format(the date, "[Day] D [of] MMM")`, `"Day 28 of Nov"`},
		{`date.format(the date, "M/D")`, `"11/28"`},
		{`date.parse(" 2026-02-03 ")`, `2026-02-03`},
		{`date.parse("2026-02-03T10:00:00Z")`, `2026-02-03T10:00:00Z`},
		{`date.parse("3 Feb")`, `error: date.parse: "3 Feb" is not a date; write YYYY-MM-DD`},
		{`date.addDays("2026-01-01", 1)`, `error: date.addDays: the first argument must be a date, got text`},
		{`date.addDays(the date, 1.5)`, `error: date.addDays: the number of days must be a whole number from -1e+06 to 1e+06`},

		// format
		{`format.number(1234567.891)`, `"1,234,567.891"`},
		{`format.number(1234567.891, 2)`, `"1,234,567.89"`},
		{`format.number(999.5, 0)`, `"1,000"`},
		{`format.number(-1234, 2)`, `"-1,234.00"`},
		{`format.number(-0.001, 2)`, `"0.00"`},
		{`format.number(12)`, `"12"`},
		{`format.money(1234.5, "USD")`, `"$1,234.50"`},
		{`format.money(-1234.5, "EUR")`, `"-€1,234.50"`},
		{`format.money(1234.5, "JPY")`, `"¥1,235"`},
		{`format.money(12, "CHF")`, `"CHF 12.00"`},
		{`format.money(-0.004, "USD")`, `"$0.00"`},
		{`format.money(34019, "USD", 0)`, `"$34,019"`},
		{`format.money(-34019.5, "USD", 0)`, `"-$34,020"`},
		{`format.money(1234.5, "JPY", 2)`, `"¥1,234.50"`},
		{`format.money(1, "USD", 1.5)`, `error: format.money: places must be a whole number from 0 to 15`},
		{`format.money(1, "usd")`, `error: format.money: the currency must be a three-letter code such as "USD", got "usd"`},
		{`format.percent(0.256)`, `"26%"`},
		{`format.percent(0.256, 1)`, `"25.6%"`},
		{`format.percent(12.5)`, `"1,250%"`},
		{`format.number("12")`, `error: format.number: the number must be a number, got text`},
		{`format.number(1, 16)`, `error: format.number: places must be a whole number from 0 to 15`},
	}
	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			if got := eval(t, tt.expr, nil); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestEmailSend(t *testing.T) {
	tests := []struct {
		name, expr string
		want       string // the message sent, or the error
	}{
		{"simple", `email.send(to: "ada@example.com", subject: "Hi", body: "Hello")`,
			`to=[<ada@example.com>] cc=[] replyTo="" subject="Hi" body="Hello"`},
		{"lists, names and options", `email.send(to: ["Ada <ada@example.com>", "bob@example.com"], cc: "c@example.com", replyTo: "help@example.com", subject: "Refund", body: "Line 1` + "\\n" + `Line 2")`,
			`to=["Ada" <ada@example.com> <bob@example.com>] cc=[<c@example.com>] replyTo="<help@example.com>" subject="Refund" body="Line 1\nLine 2"`},
		{"subject on one line", `email.send(to: "a@example.com", subject: "Two` + "\\n" + `lines  here", body: "")`,
			`to=[<a@example.com>] cc=[] replyTo="" subject="Two lines here" body=""`},
		{"empty replyTo ignored", `email.send(to: "a@example.com", subject: "s", body: "b", replyTo: empty)`,
			`to=[<a@example.com>] cc=[] replyTo="" subject="s" body="b"`},
		{"positional", `email.send("a@example.com", "s", "b")`,
			`error: email.send: takes named arguments: to:, and subject: and body: or template: and data:, and optionally cc: and replyTo:`},
		{"missing", `email.send(to: "a@example.com")`, `error: email.send: needs subject:, body:`},

		// Templates (issue #20).
		{"template", `email.send(to: "a@example.com", template: "overdue", data: {borrower: "Ansel", days: 6, due: date.parse("2026-11-24"), item: {name: "Sony A7"}, note: empty})`,
			`to=[<a@example.com>] cc=[] replyTo="" subject="Sony A7 is 6 days late" body="Hi Ansel,\n\nPlease bring back the Sony A7 (due 2026-11-24)."`},
		{"template without data", `email.send(to: "a@example.com", template: "plain")`,
			`to=[<a@example.com>] cc=[] replyTo="" subject="Hello" body="No placeholders."`},
		{"template field missing", `email.send(to: "a@example.com", template: "overdue", data: {borrower: "Ansel"})`,
			`error: email.send: template "overdue": {{item.name}}: data has no field "item"`},
		{"template nested field missing", `email.send(to: "a@example.com", template: "overdue", data: {item: {}, days: 1})`,
			`error: email.send: template "overdue": {{item.name}}: item has no field "name"`},
		{"template unknown", `email.send(to: "a@example.com", template: "nope")`,
			`error: email.send: template: there is no email template "nope" (emails/nope.yaml)`},
		{"template and subject", `email.send(to: "a@example.com", template: "plain", subject: "s")`,
			`error: email.send: takes template: or subject:, not both; the template has its own`},
		{"data without template", `email.send(to: "a@example.com", subject: "s", body: "b", data: {})`,
			`error: email.send: data: fills a template; give template: too`},
		{"data not a record", `email.send(to: "a@example.com", template: "plain", data: [1])`,
			`error: email.send: data: needs a record, got list`},
		{"unknown", `email.send(to: "a@example.com", subject: "s", body: "b", from: "me@example.com")`,
			`error: email.send: has no argument named "from"`},
		{"bad address", `email.send(to: "not an address", subject: "s", body: "b")`,
			`error: email.send: to: "not an address" is not an email address`},
		{"no recipients", `email.send(to: empty, subject: "s", body: "b")`, `error: email.send: to: needs at least one address`},
		{"address not text", `email.send(to: [1], subject: "s", body: "b")`, `error: email.send: to: must be text, got number`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &fakeMailer{}
			got := eval(t, tt.expr, m)
			if got == "" && len(m.sent) == 1 { // send returns empty
				s := m.sent[0]
				got = fmt.Sprintf("to=%v cc=%v replyTo=%q subject=%q body=%q", s.To, s.Cc, s.ReplyTo, s.Subject, s.Body)
			}
			if got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestEmailUnavailableAndFailing(t *testing.T) {
	send := `email.send(to: "a@example.com", subject: "s", body: "b")`
	if got := eval(t, send, nil); got != "error: email.send: email is not set up here; add an email section to elmsley.yaml" {
		t.Errorf("no mailer: %s", got)
	}
	if got := eval(t, send, &fakeMailer{err: errors.New("connection refused")}); got != "error: email.send: connection refused" {
		t.Errorf("failing mailer: %s", got)
	}
}

func TestNames(t *testing.T) {
	got := fmt.Sprint(Names())
	want := "map[date:[addBusinessDays addDays addMonths businessDaysBetween daysBetween endOfMonth format isBusinessDay isWeekend parse startOfMonth] " +
		"email:[send] " +
		"finance:[allocate futureValue irr margin markup npv payment percentChange presentValue round withTax withoutTax] " +
		"format:[money number percent] " +
		"math:[acos asin atan atan2 binomial cbrt ceil clamp cos degrees e exp factorial floor gcd hypot isPrime lcm log log10 log2 pi pow radians sign sin sqrt tan trunc] " +
		"random:[chance number pick shuffle] " +
		"stats:[correlation count mean median mode percentile stdev sum variance] " +
		"text:[endsWith join lower replace split startsWith trim upper] " +
		"units:[convert list]]"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// Calendar days compare by day, whatever the server's time zone: data holds
// them at UTC midnight, and so must the date and date.parse.
func TestTimeZones(t *testing.T) {
	saved := time.Local
	t.Cleanup(func() { time.Local = saved })
	stored := interp.Date{T: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), DateOnly: true} // as from seed or Postgres
	for _, zone := range []string{"Pacific/Kiritimati", "Pacific/Pago_Pago", "Africa/Johannesburg"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Skipf("no zone data: %v", err)
		}
		time.Local = loc
		// Early in the local morning, when UTC is still on another day.
		now := time.Date(2026, 11, 28, 0, 30, 0, 0, loc)
		ip := interp.New(interp.Options{Modules: Modules(nil, nil), Now: func() time.Time { return now }})
		run := func(expr string) string {
			file, errs := parser.ParseFile([]byte("function f\n  return " + expr + "\nend f\n"))
			if len(errs) > 0 {
				t.Fatal(errs)
			}
			v, err := ip.Call(context.Background(), []*interp.Script{interp.NewScript("t.pat", file)}, "f")
			if err != nil {
				return "error: " + err.Error()
			}
			return interp.FormatText(v)
		}
		if got := run(`date.parse("2026-11-20")`); got != "2026-11-20" || !interp.Equal(mustDate(t, ip, `date.parse("2026-11-20")`), stored) {
			t.Errorf("%s: date.parse = %s, not equal to a stored day", zone, got)
		}
		for expr, want := range map[string]string{
			`the date`:                             "2026-11-28",
			`date.daysBetween(the time, the date)`: "0",
			`date.daysBetween(date.parse("2026-11-20"), the date)`: "8",
			`date.format(the date, "D MMM")`:                       "28 Nov",
		} {
			if got := run(expr); got != want {
				t.Errorf("%s: %s = %s, want %s", zone, expr, got, want)
			}
		}
	}
}

func mustDate(t *testing.T, ip *interp.Interp, expr string) interp.Value {
	t.Helper()
	file, _ := parser.ParseFile([]byte("function f\n  return " + expr + "\nend f\n"))
	v, err := ip.Call(context.Background(), []*interp.Script{interp.NewScript("t.pat", file)}, "f")
	if err != nil {
		t.Fatal(err)
	}
	return v
}
