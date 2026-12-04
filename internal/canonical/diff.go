package canonical

import (
	"sort"
	"strconv"
)

// Diff lists where two generic JSON values differ semantically (member order ignored), as
// "path: got … want …" lines, at most limit of them (0 for all). Array elements are compared by
// position; a length mismatch is reported once for the array.
func Diff(got, want any, limit int) []string {
	var out []string
	var walk func(path string, g, w any)
	walk = func(path string, g, w any) {
		if limit > 0 && len(out) >= limit {
			return
		}
		if Equal(g, w) {
			return
		}
		gm, gok := g.(map[string]any)
		wm, wok := w.(map[string]any)
		if gok && wok {
			keys := map[string]bool{}
			for k := range gm {
				keys[k] = true
			}
			for k := range wm {
				keys[k] = true
			}
			sorted := make([]string, 0, len(keys))
			for k := range keys {
				sorted = append(sorted, k)
			}
			sort.Slice(sorted, func(i, j int) bool { return LessUTF16(sorted[i], sorted[j]) })
			for _, k := range sorted {
				gv, gin := gm[k]
				wv, win := wm[k]
				switch {
				case !gin:
					out = append(out, join(path, k)+": missing (want "+short(wv)+")")
				case !win:
					out = append(out, join(path, k)+": unexpected "+short(gv))
				default:
					walk(join(path, k), gv, wv)
				}
				if limit > 0 && len(out) >= limit {
					return
				}
			}
			return
		}
		gl, gok := g.([]any)
		wl, wok := w.([]any)
		if gok && wok && len(gl) == len(wl) {
			for i := range gl {
				walk(join(path, strconv.Itoa(i)), gl[i], wl[i])
			}
			return
		}
		if gok && wok {
			out = append(out, path+": "+strconv.Itoa(len(gl))+" items, want "+strconv.Itoa(len(wl)))
			return
		}
		out = append(out, path+": got "+short(g)+" want "+short(w))
	}
	walk("", got, want)
	return out
}

func join(path, k string) string {
	if path == "" {
		return k
	}
	return path + "." + k
}

func short(v any) string {
	s := String(v)
	if r := []rune(s); len(r) > 120 {
		return string(r[:117]) + "…"
	}
	return s
}
