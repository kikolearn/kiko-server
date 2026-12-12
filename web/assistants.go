package web

import "strings"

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
	Setup    string // power users: a command or config to copy; {URL} becomes the connector address
	Checked  string
}

const (
	FREE       = "Works on a free account"
	PAID       = "Needs a paid plan"
	DEVELOPERS = "For power users"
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
	{Name: "Le Chat / Vibe (Mistral)", Group: FREE, Plans: "Free, Pro and Student.",
		Source: "https://help.mistral.ai/en/articles/393572-configuring-a-custom-connector",
		Link:   "https://chat.mistral.ai", Where: "Web app → Context → Connectors → Connect → Add connector → Custom; name it Kiko, paste the address, save. In a chat: + → Connectors (older menus: Intelligence → Connectors → + Add connector → Custom MCP connector)",
		Note: "Vibe asks before each Kiko action that changes something. To stop that: Context → Connectors → Kiko → Tools, and switch the drop-down at the top of the list (it says “Ask”) to allow, which sets all of them at once. Start your request with “Use Kiko to …”.", TestedOn: "free plan", Checked: "Dec 2026"},
	{Name: "ChatGPT", Group: PAID, Plans: "Paid plans (Plus, Pro; Business and Enterprise: an admin may need to allow it). Not Free or Go.",
		Source: "https://help.openai.com/en/articles/12584461-developer-mode-and-mcp-connectors",
		Link:   "https://chatgpt.com/plugins", Where: "Plugins → + → Add custom MCP server. Fill in only: Name = Kiko, Server URL = the address, Authentication = OAuth; leave the rest; tick “I understand and want to continue”; Create as a plugin (older menus: Settings → Apps → Developer mode)",
		Note: "Add it on the website, not the phone app.", TestedOn: "paid plan", Checked: "Dec 2026"},
	{Name: "Perplexity", Group: PAID, Plans: "Paid plans (Pro and up). Perplexity's help pages don't list the plans; free accounts don't see the option.",
		Link: "https://www.perplexity.ai/settings", Where: "Settings → Connectors → + Custom connector → Remote", Checked: "Dec 2026"},
	{Name: "Microsoft 365 Copilot", Group: PAID, Plans: "Work and school accounts with a Copilot licence; your IT admin adds it.",
		Link: "https://admin.microsoft.com", Where: "(admin) Copilot → Connectors → Create a new connector → Connect to MCP server",
		Note: "Not the free personal Copilot app.", Checked: "Dec 2026"},
	{Name: "Claude Code", Group: DEVELOPERS, Plans: "Any Claude plan. A Kiko connector you added on claude.ai already shows up in Claude Code when you use the same account.",
		Source: "https://code.claude.com/docs/en/mcp",
		Where:  "Run this in a terminal, then type /mcp in Claude Code and choose Kiko to sign in.",
		Setup:  "claude mcp add --transport http kiko {URL}", Checked: "Dec 2026"},
	{Name: "VS Code (GitHub Copilot agent mode)", Group: DEVELOPERS, Plans: "Any Copilot plan, including Copilot Free.",
		Source: "https://code.visualstudio.com/docs/copilot/reference/mcp-configuration",
		Where: "Copilot is built into VS Code now: don't install anything. " +
			"1. Restart VS Code if it asks you to (to finish an update). " +
			"2. Click Sign In (top right) and sign in with GitHub. Without a Copilot plan you get Copilot Free. " +
			"3. If chat still says it's off, or Extensions says GitHub Copilot Chat is “disabled globally by the user”: open Settings (Ctrl+, / Mac: Cmd+,), search “disable AI features” and untick it; or in Extensions click the gear next to GitHub Copilot Chat → Enable. " +
			"4. Press Ctrl+Shift+P (Mac: Cmd+Shift+P), type “MCP: Add Server” and press Enter. Choose HTTP, paste the address below, name it Kiko, and choose Global. " +
			"5. Your browser opens Kiko's sign-in: sign in and tap Allow (if it doesn't, Ctrl+Shift+P → “MCP: List Servers” → Kiko → Start or Authenticate). " +
			"6. Open the chat (Ctrl+Alt+I, Mac: Ctrl+Cmd+I), pick Agent, and type “Use Kiko to …”.",
		Note: "Prefer a file? Put {\"servers\": {\"kiko\": {\"type\": \"http\", \"url\": \"<the address>\"}}} in .vscode/mcp.json.", Checked: "Dec 2026"},
	{Name: "Cursor", Group: DEVELOPERS, Plans: "Any plan.",
		Where: "Put this in ~/.cursor/mcp.json (all projects) or .cursor/mcp.json (one project), then Settings → MCP → Kiko → Connect to sign in.",
		Setup: "{\n  \"mcpServers\": {\n    \"kiko\": { \"url\": \"{URL}\" }\n  }\n}", Checked: "Dec 2026"},
}

// SetupFor: the assistant's command or config with this server's connector address in it.
func SetupFor(a Assistant, mcpURL string) string { return strings.ReplaceAll(a.Setup, "{URL}", mcpURL) }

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

// KNOWN_ASSISTANT_SITES: where each assistant's sign-in comes back to, so the "Allow access?"
// page can say "Claude" instead of the app name it registered with (e.g. "mistral-mcp-client").
// Safe to show: the sign-in only ever goes back to that site.
var KNOWN_ASSISTANT_SITES = []struct{ Site, Name string }{
	{"claude.ai", "Claude"}, {"claude.com", "Claude"}, {"anthropic.com", "Claude"},
	{"chatgpt.com", "ChatGPT"}, {"openai.com", "ChatGPT"},
	{"gemini.google.com", "Gemini"}, {"google.com", "Gemini"},
	{"grok.com", "Grok"}, {"x.ai", "Grok"},
	{"mistral.ai", "Le Chat / Vibe (Mistral)"},
	{"perplexity.ai", "Perplexity"},
	{"microsoft.com", "Microsoft Copilot"}, {"office.com", "Microsoft Copilot"}, {"cloud.microsoft", "Microsoft Copilot"},
	{"vscode.dev", "VS Code"}, {"cursor.com", "Cursor"},
}

// AssistantForSite: the assistant whose sign-in returns to this host ("" when unknown).
func AssistantForSite(host string) string {
	host = strings.ToLower(host)
	for _, k := range KNOWN_ASSISTANT_SITES {
		if host == k.Site || strings.HasSuffix(host, "."+k.Site) {
			return k.Name
		}
	}
	return ""
}
