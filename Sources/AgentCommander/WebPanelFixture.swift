import Foundation

// FIXTURE ONLY. A sample web panel for the design preview, the headless pictures and the web
// panel host's tests. Its plugin, its lines and its figures are made up. Nothing here is shipped
// to a plugin author: a real panel's files come from its installed package.
//
// The panel is the sample Plant Monitor plugin's "Line status": three production lines, each
// with its state and its rate. It is drawn with the host's CSS variables only, so it follows
// the theme, and it has no inline script, as the host's policy requires.

enum WebPanelFixture {
    static let plugin = "acme.plant"
    static let page = "acme.plant.lines"
    static let entry = "panel/index.html"

    static func spec(hosts: [String] = []) -> WebPanelSpec {
        WebPanelSpec(plugin: plugin, page: page, entry: entry, hosts: hosts)
    }

    static let files: [String: String] = ["panel/index.html": html, "panel/panel.css": css, "panel/panel.js": script]

    /// Serves the fixture's files, or the ones passed in.
    static func source(_ files: [String: String] = files) -> WebPanelFiles {
        { path in
            guard let text = files[path] else { throw CocoaError(.fileNoSuchFile) }
            return Data(text.utf8)
        }
    }

    /// Answers every command with its own name, as the sample plugin would acknowledge it.
    static let command: WebPanelCommand = { name, _ in "{\"ok\":true,\"command\":\"\(name)\"}" }

    static let html = """
    <!doctype html>
    <html lang="en">
    <head>
      <meta charset="utf-8">
      <title>Line status</title>
      <link rel="stylesheet" href="panel.css">
    </head>
    <body>
      <main>
        <header>
          <h1>Line status</h1>
          <p id="summary">Reading the lines…</p>
        </header>
        <ol id="lines" aria-label="Production lines"></ol>
        <footer>
          <button id="refresh" type="button">Read again</button>
          <span id="answer" role="status"></span>
        </footer>
      </main>
      <script src="panel.js"></script>
    </body>
    </html>
    """

    static let css = """
    :root { color-scheme: dark; }
    * { box-sizing: border-box; }
    body {
      margin: 0;
      padding: 20px 22px;
      background: var(--ac-color-window);
      color: var(--ac-color-foreground);
      font: var(--ac-type-body-weight) var(--ac-type-body-size) / 1.45 var(--ac-font-sans);
    }
    h1 { margin: 0; font-size: var(--ac-type-title-size); font-weight: var(--ac-type-title-weight); }
    #summary { margin: 4px 0 18px; color: var(--ac-color-secondary); font-size: var(--ac-type-sub-size); }
    ol { list-style: none; margin: 0; padding: 0; display: grid; gap: 1px; background: var(--ac-color-hair);
         border: 1px solid var(--ac-color-hair); border-radius: var(--ac-radius-tile); overflow: hidden; }
    li { display: grid; grid-template-columns: 12px 1fr auto auto; align-items: center; gap: 14px;
         padding: 12px 16px; background: var(--ac-color-panel); }
    li .lamp { width: 8px; height: 8px; border-radius: 50%; background: var(--ac-color-working); }
    li[data-state="slow"] .lamp { background: var(--ac-color-attention); }
    li[data-state="stopped"] .lamp { background: var(--ac-color-failure); }
    li .name { font-size: var(--ac-type-name-size); font-weight: var(--ac-type-name-weight); }
    li .state { color: var(--ac-color-secondary); font-size: var(--ac-type-sub-size); }
    li[data-state="slow"] .state { color: var(--ac-color-attention); }
    li[data-state="stopped"] .state { color: var(--ac-color-failure); }
    li .rate { font: var(--ac-type-data-weight) var(--ac-type-data-size) var(--ac-font-mono);
               font-variant-numeric: tabular-nums; min-width: 9ch; text-align: right; }
    footer { display: flex; align-items: center; gap: 12px; margin-top: 16px; }
    button { font: inherit; font-size: var(--ac-type-sub-size); color: var(--ac-color-foreground);
             background: var(--ac-color-well); border: 1px solid var(--ac-color-border);
             border-radius: var(--ac-radius-control); padding: 5px 12px; }
    button:focus-visible { outline: 2px solid var(--ac-color-focus); outline-offset: 2px; }
    #answer { color: var(--ac-color-secondary); font-size: var(--ac-type-sub-size); }
    """

    static let script = """
    (function () {
      var lines = [
        { name: "Line 1, moulding", state: "running", label: "Running", rate: "412 / h" },
        { name: "Line 2, assembly", state: "slow", label: "Slow since 14:20", rate: "188 / h" },
        { name: "Line 3, packing", state: "stopped", label: "Stopped, guard open", rate: "0 / h" }
      ];
      var list = document.getElementById("lines");
      lines.forEach(function (line) {
        var item = document.createElement("li");
        item.dataset.state = line.state;
        [["lamp", ""], ["name", line.name], ["state", line.label], ["rate", line.rate]].forEach(function (part) {
          var span = document.createElement("span");
          span.className = part[0];
          span.textContent = part[1];
          item.appendChild(span);
        });
        list.appendChild(item);
      });
      document.getElementById("summary").textContent = "3 lines. 1 running, 1 slow, 1 stopped.";
      document.documentElement.dataset.panel = "drawn";
      var answer = document.getElementById("answer");
      document.getElementById("refresh").addEventListener("click", function () {
        if (!window.agentCommander) { return; }
        window.agentCommander.command("lines.read").then(
          function () { answer.textContent = "Read again."; },
          function (error) { answer.textContent = String(error); });
      });
      if (window.agentCommander) { window.agentCommander.ready(); }
    })();
    """
}
