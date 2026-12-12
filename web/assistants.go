package web

// Which AI assistants can use Kiko (a remote MCP server with OAuth sign-in), on which plans, and
// where to add it. Menus move often: Checked says when each line was last looked at, and Tested
// whether someone has really connected that assistant to Kiko.

type Assistant struct {
	Name    string
	Plans   string // which plans can add a custom connector
	Link    string // opens the page where the connector is added
	Where   string // the menu names, for when the link doesn't open the right page
	Note    string
	Tested  bool // connected to Kiko and made something for real
	Checked string
}

var ASSISTANTS = []Assistant{
	{Name: "Claude", Plans: "Free (one custom connector), Pro, Max. Team and Enterprise: an owner adds it first.",
		Link: "https://claude.ai/plugins", Where: "Plugins (left sidebar) → Add ⌄ (top right) → Add custom connector. Older menus: Customize → Connectors",
		Note: "Add it on the website or desktop app; it then works in the phone app too.", Tested: true, Checked: "Dec 2026"},
	{Name: "ChatGPT", Plans: "Paid plans (Plus, Pro; Business and Enterprise: an admin may need to allow it). Not Free or Go.",
		Link: "https://chatgpt.com/plugins", Where: "Plugins → + → Add custom MCP server (older menus: Settings → Apps → Developer mode)",
		Note: "Add it on the website, not the phone app.", Tested: true, Checked: "Dec 2026"},
	{Name: "Gemini", Plans: "Free personal Google accounts work (seen Dec 2026); paid plans too. Work and school accounts may not have it yet.",
		Link: "https://gemini.google.com", Where: "Menu ☰ (top left) → Connectors (tab at the top) → + Custom (top right, next to Search)",
		Note: "New in late 2026, so menus may differ.", Checked: "Dec 2026"},
	{Name: "Grok", Plans: "Probably every plan, including free. Business: an admin adds it first.",
		Link: "https://grok.com/connectors", Where: "Connectors → New connector → Custom", Checked: "Dec 2026"},
	{Name: "Microsoft 365 Copilot", Plans: "Work and school accounts with a Copilot licence; your IT admin adds it.",
		Link: "https://admin.microsoft.com", Where: "(admin) Copilot → Connectors → Create a new connector → Connect to MCP server",
		Note: "Not the free personal Copilot app.", Checked: "Dec 2026"},
	{Name: "Perplexity", Plans: "Pro and Enterprise.",
		Link: "https://www.perplexity.ai/settings", Where: "Settings → Connectors → + Custom connector → Remote", Checked: "Dec 2026"},
	{Name: "Le Chat (Mistral)", Plans: "Free, Pro and Student.",
		Link: "https://chat.mistral.ai", Where: "Side panel → Intelligence → Connectors → + Add connector → Custom MCP connector", Checked: "Dec 2026"},
	{Name: "Developers: VS Code, Cursor, Claude Code", Plans: "Any MCP client that can add a remote (HTTP) server with OAuth.",
		Where: "Add the address as a remote MCP server; it opens Kiko's sign-in page in your browser.", Checked: "Dec 2026"},
}
