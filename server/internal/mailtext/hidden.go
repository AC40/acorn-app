package mailtext

import (
	"regexp"

	"golang.org/x/net/html"
)

// A mail can hold words that a mail program does not show: the preview line
// of a newsletter, or an order for the assistant that reads the mail. The
// reader and their bot must see the same mail, so such words are left out.
// Words in the colour of the background, or hidden by a rule in a <style>
// block, are not found.
var hiddenStyle = regexp.MustCompile(`(?i)(^|[;\s])(display\s*:\s*none|visibility\s*:\s*(hidden|collapse)|font-size\s*:\s*0*\.?0+\s*(px|pt|em|rem|%)?\s*(!important\s*)?($|;)|opacity\s*:\s*0*\.?0+\s*(!important\s*)?($|;)|mso-hide\s*:\s*all|max-height\s*:\s*0(px)?\s*(!important\s*)?($|;))`)

// hides reports an attribute that takes its element out of view.
func hides(a html.Attribute) bool {
	return a.Key == "hidden" || a.Key == "style" && hiddenStyle.MatchString(a.Val)
}
