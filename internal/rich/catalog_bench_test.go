package rich

import "testing"

func BenchmarkCatalog(b *testing.B) {
	c := DefaultCatalog()
	for _, q := range []string{"settings", "оплата сбп"} {
		b.Run(q, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, ok := c.Pick(q, SearchOptions{PreferWhite: true}); !ok {
					b.Fatal(q)
				}
			}
		})
	}
}

func TestPickMatchesFullRanking(t *testing.T) {
	c := DefaultCatalog()
	for _, q := range []string{"settings", "оплата сбп", "✅", "", "x", "профиль", "delete"} {
		for _, opts := range []SearchOptions{{}, {WhiteOnly: true, PreferWhite: true}, {Packs: []string{"tgiosicons"}}} {
			opts.Limit = c.Len()
			all := c.Search(q, opts)
			first, ok := c.Pick(q, opts)
			if ok != (len(all) > 0) || ok && first.ID != all[0].Entry.ID {
				t.Fatalf("inconsistent ranking for %q", q)
			}
		}
	}
}
