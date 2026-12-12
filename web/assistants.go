package web

// Which AI assistants can use Kiko (a remote MCP server with OAuth sign-in), on which plans, and
// where to add it. Menus move often: Checked says when each line was last looked at, and Tested
// whether someone has really connected that assistant to Kiko.

type Assistant struct {
	Name     string
	Group    string // FREE, PAID or DEVELOPERS: which heading it is listed under
	Plans    string // which plans can add a custom connector
	Source   string // the official page that says so ("" when none says it)
	Link     string // opens the page where the connector is added
	Where    string // the menu names, for when the link doesn't open the right page
	Note     string
	TestedOn string // the plan we connected it to Kiko on and made something for real; "" = not yet
	Checked  string
}

const (
	FREE       = "Works on a free account"
	PAID       = "Needs a paid plan"
	DEVELOPERS = "For developers"
)

// ASSISTANT_GROUPS: the headings on /teach/assistants, in order.
var ASSISTANT_GROUPS = []string{FREE, PAID, DEVELOPERS}

var ASSISTANTS = []Assistant{
	{Name: "Claude", Group: FREE, Plans: "Free (one custom connector), Pro, Max. Team and Enterprise: an owner adds it first.",
		Source: "https://support.claude.com/en/articles/11175166-get-started-with-custom-connectors-using-remote-mcp",
		Link:   "https://claude.ai/plugins", Where: "Plugins (left sidebar) → Add ⌄ (top right) → Add custom connector. Older menus: Customize → Connectors",
		Note: "Add it on the website or desktop app; it then works in the phone app too.", TestedOn: "free plan", Checked: "Dec 2026"},
	{Name: "Gemini", Group: FREE, Plans: "Free and paid personal Google accounts (18+). Work and school accounts can't add it yet.",
		Source: "https://support.google.com/gemini/answer/17209137",
		Link:   "https://gemini.google.com", Where: "Menu ☰ (top left) → Connectors (tab at the top) → + Custom (top right, next to Search). Some accounts: Settings → Connected apps → Add a custom app",
		Note:     "Start your request with “Use Kiko to …” (or Gemini may use Google Maps instead), and tap “Always allow” when it asks. Add it on the website; it then works in the phone app too.",
		TestedOn: "free plan", Checked: "Dec 2026"},
	{Name: "Grok", Group: FREE, Plans: "Every plan, including free (xAI: “available to all Grok users”). Business and Enterprise: an admin adds it first.",
		Source: "https://docs.grok.com/grok/connectors",
		Link:   "https://grok.com", Where: "In a chat, tap + in the message box → Add connector → scroll to the very bottom of the list → Create custom connector (the grok.com/connectors page may not show the button)",
		Note: "Start your request with “Use Kiko to …” or Grok may search the web instead.", TestedOn: "paid plan", Checked: "Dec 2026"},
	{Name: "Le Chat (Mistral)", Group: FREE, Plans: "Free, Pro and Student.",
		Source: "https://help.mistral.ai/en/articles/393572-configuring-a-custom-connector",
		Link:   "https://chat.mistral.ai", Where: "Side panel → Intelligence → Connectors → + Add connector → Custom MCP connector", Checked: "Dec 2026"},
	{Name: "ChatGPT", Group: PAID, Plans: "Paid plans (Plus, Pro; Business and Enterprise: an admin may need to allow it). Not Free or Go.",
		Source: "https://help.openai.com/en/articles/12584461-developer-mode-and-mcp-connectors",
		Link:   "https://chatgpt.com/plugins", Where: "Plugins → + → Add custom MCP server. Fill in only: Name = Kiko, Server URL = the address, Authentication = OAuth; leave the rest; tick “I understand and want to continue”; Create as a plugin (older menus: Settings → Apps → Developer mode)",
		Note: "Add it on the website, not the phone app.", TestedOn: "paid plan", Checked: "Dec 2026"},
	{Name: "Perplexity", Group: PAID, Plans: "Paid plans (Pro and up). Perplexity's help pages don't list the plans; free accounts don't see the option.",
		Link: "https://www.perplexity.ai/settings", Where: "Settings → Connectors → + Custom connector → Remote", Checked: "Dec 2026"},
	{Name: "Microsoft 365 Copilot", Group: PAID, Plans: "Work and school accounts with a Copilot licence; your IT admin adds it.",
		Link: "https://admin.microsoft.com", Where: "(admin) Copilot → Connectors → Create a new connector → Connect to MCP server",
		Note: "Not the free personal Copilot app.", Checked: "Dec 2026"},
	{Name: "VS Code, Cursor, Claude Code", Group: DEVELOPERS, Plans: "Any MCP client that can add a remote (HTTP) server with OAuth.",
		Where: "Add the address as a remote MCP server; it opens Kiko's sign-in page in your browser.", Checked: "Dec 2026"},
}

// AssistantsIn: the assistants under one heading, in list order.
func AssistantsIn(list []Assistant, group string) []Assistant {
	out := []Assistant{}
	for _, a := range list {
		if a.Group == group {
			out = append(out, a)
		}
	}
	return out
}
