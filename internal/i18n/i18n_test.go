package i18n

import "testing"

func TestNormalizeAndFallback(t *testing.T) {
	if got := Normalize("ru-RU"); got != "ru" {
		t.Fatalf("expected ru, got %q", got)
	}
	if got := Normalize("uk_UA"); got != "uk" {
		t.Fatalf("expected uk, got %q", got)
	}
	if got := Normalize("ja-JP"); got != "en" {
		t.Fatalf("expected fallback en, got %q", got)
	}
	if got := Normalize(""); got != "en" {
		t.Fatalf("expected default en, got %q", got)
	}

	// Ensure every key in English exists in every supported locale.
	en := catalog["en"]
	for _, l := range Supported() {
		loc := catalog[l.Code]
		for k := range en {
			if loc[k] == "" {
				t.Errorf("locale %q missing key %q", l.Code, k)
			}
		}
	}
}
