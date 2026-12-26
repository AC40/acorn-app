package mailtext

import "testing"

func TestAnswersAroundQuotesStay(t *testing.T) {
	for _, c := range []struct{ name, in, trimmed, own string }{
		{"below", "Hi Bob,\n\nOn Monday Anna wrote:\n> Is it done?\n\nYes, done.", "Hi Bob,\n\nYes, done.", "Hi Bob,\n\nYes, done."},
		{"below, nothing before", "On Monday Anna wrote:\n> Is it done?\n\nYes, done.", "Yes, done.", "Yes, done."},
		{"between", "On Monday Anna wrote:\n\n> One?\nYes.\n> Two?\nNo.", "Yes.\nNo.", "Yes.\nNo."},
		{"a quote the writer put in", "> One?\nYes.\n> old", "> One?\nYes.", "Yes."},
		{"above", "Yes.\r\n\r\nOn Monday Anna wrote:\r\n> Is it done?\r\n", "Yes.", "Yes."},
		{"history without marks", "Yes.\n\nOn Monday Anna wrote:\nIs it done?", "Yes.", "Yes."},
		{"Outlook", "Yes.\n\nFrom: Anna\nSent: Monday\nTo: Bob\n\nIs it done?", "Yes.", "Yes."},
		{"original message", "Yes.\n\n-----Original Message-----\nIs it done?", "Yes.", "Yes."},
		{"nothing but a quote", "On Monday Anna wrote:\n> Is it done?", "On Monday Anna wrote:\n> Is it done?", ""},
		{"nothing but a forward", "From: Anna\nSubject: Offer\n\nIt costs 5.", "From: Anna\nSubject: Offer\n\nIt costs 5.", ""},
	} {
		if got := TrimQuoted(c.in); got != c.trimmed {
			t.Errorf("TrimQuoted, %s: %q", c.name, got)
		}
		if got := OwnWords(c.in); got != c.own {
			t.Errorf("OwnWords, %s: %q", c.name, got)
		}
	}
}
