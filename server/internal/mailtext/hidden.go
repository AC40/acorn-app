package mailtext

import (
	"regexp"

	"golang.org/x/net/html"
)

var hiddenStyle = regexp.MustCompile(`(?i)(^|[;\s])(display\s*:\s*none|visibility\s*:\s*(hidden|collapse)|font-size\s*:\s*0*\.?0+\s*(px|pt|em|rem|%)?\s*(!important\s*)?($|;)|opacity\s*:\s*0*\.?0+\s*(!important\s*)?($|;)|mso-hide\s*:\s*all|max-height\s*:\s*0(px)?\s*(!important\s*)?($|;))`)

func hides(a html.Attribute) bool {
	return a.Key == "hidden" || a.Key == "style" && hiddenStyle.MatchString(a.Val)
}
