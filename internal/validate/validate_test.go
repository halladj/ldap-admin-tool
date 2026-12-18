package validate

import "testing"

func TestUID(t *testing.T) {
	for _, ok := range []string{"jdoe", "j.doe", "jdoe2", "a"} {
		if err := UID(ok); err != nil {
			t.Errorf("UID(%q) unexpected error: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "JDoe", "1abc", "j doe", "a,b", "a=b", "../x", "abcdefghijklmnopqrstuvwxyzabcdefg"} {
		if err := UID(bad); err == nil {
			t.Errorf("UID(%q) expected error", bad)
		}
	}
}

func TestGroupName(t *testing.T) {
	for _, ok := range []string{"printing-a", "admins-cups", "2fa"} {
		if err := GroupName(ok); err != nil {
			t.Errorf("GroupName(%q) unexpected error: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "Admins", "a,ou=x", "a+b", "a b"} {
		if err := GroupName(bad); err == nil {
			t.Errorf("GroupName(%q) expected error", bad)
		}
	}
}

func TestEmail(t *testing.T) {
	if err := Email("jdoe@example.com"); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	for _, bad := range []string{"", "jdoe", "John <jdoe@example.com>", "jdoe@example.com\r\nBcc: x@y.z", "a@b.c,d@e.f"} {
		if err := Email(bad); err == nil {
			t.Errorf("Email(%q) expected error", bad)
		}
	}
}

func TestDefaultUID(t *testing.T) {
	cases := map[[2]string]string{
		{"John", "Doe"}:          "jdoe",
		{"Élodie", "Ben Ali"}:    "benali", // non-ASCII first letter dropped, space removed
		{"  anna", "O'Neil-Ray"}: "aoneilray",
	}
	for in, want := range cases {
		if got := DefaultUID(in[0], in[1]); got != want {
			t.Errorf("DefaultUID(%q,%q) = %q, want %q", in[0], in[1], got, want)
		}
	}
}

func TestPersonName(t *testing.T) {
	if err := PersonName("first_name", "Ahmed-Chawki"); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	for _, bad := range []string{"", "   ", "a\nb"} {
		if err := PersonName("first_name", bad); err == nil {
			t.Errorf("PersonName(%q) expected error", bad)
		}
	}
}
