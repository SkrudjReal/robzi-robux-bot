package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/SkrudjReal/robzi-robux-bot/internal/rich"
)

func main() {
	top := flag.Int("top", 3, "number of matches per query")
	color := flag.Bool("color", false, "allow colored/non-white packs without white bias")
	whiteOnly := flag.Bool("white-only", false, "restrict strictly to white/adaptive icons")
	pack := flag.String("pack", "", "comma-separated pack filter (e.g. tgiosicons,Crypto_Emoji,SocialEmojis)")
	asJSON := flag.Bool("json", false, "output JSON")
	flag.Parse()

	queries := flag.Args()
	if len(queries) == 0 {
		fmt.Fprintf(os.Stderr, "Usage: emoji-pick [-top 3] [-color] [-white-only] [-pack tgiosicons] [-json] <query1> [query2...]\n")
		fmt.Fprintf(os.Stderr, "Catalog loaded: %d described emojis.\n", rich.DefaultCatalog().Len())
		os.Exit(2)
	}

	var packs []string
	if strings.TrimSpace(*pack) != "" {
		for _, p := range strings.Split(*pack, ",") {
			if p = strings.TrimSpace(p); p != "" {
				packs = append(packs, p)
			}
		}
	}

	opts := rich.SearchOptions{
		PreferWhite: !*color && len(packs) == 0,
		WhiteOnly:   *whiteOnly,
		Packs:       packs,
		Limit:       *top,
	}

	if *asJSON {
		out := make(map[string][]rich.EmojiMatch, len(queries))
		for _, q := range queries {
			out[q] = rich.SearchEmoji(q, opts)
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(out)
		return
	}

	for _, q := range queries {
		hits := rich.SearchEmoji(q, opts)
		fmt.Printf("=== %s (%d hits) ===\n", q, len(hits))
		for i, h := range hits {
			tag := "color"
			if h.Entry.TextColor {
				tag = "white/adaptive"
			} else if h.Entry.White {
				tag = "white"
			}
			fmt.Printf("  %d. [%s | %s | score=%.1f] id=%d alt=%s | %s\n",
				i+1, h.Entry.Pack, tag, h.Score, h.Entry.ID, h.Entry.Alt, h.Entry.Description)
		}
	}
}
