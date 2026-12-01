// Domains: the list, the creation form, and the detail with its settings.
(function () {
  "use strict";
  var LP = window.LP;
  var h = LP.h;
  var t = LP.t;

  // randomKey returns a 256-bit key, base64url, from the browser's secure generator.
  LP.randomKey = function () {
    var raw = new Uint8Array(32);
    window.crypto.getRandomValues(raw);
    var bin = "";
    raw.forEach(function (b) { bin += String.fromCharCode(b); });
    return btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
  };

  // listValue turns "a, b" or one per line into a clean list.
  LP.listValue = function (text) {
    return String(text || "").split(/[,\n]/).map(function (s) { return s.trim(); }).filter(Boolean);
  };

  // keyBox shows a key once, with a copy button. Nothing keeps it afterwards.
  LP.keyBox = function (label, key) {
    var code = h("code", { text: key });
    var copy = h("button", { class: "btn btn-sm", type: "button", text: t("Copy") });
    copy.addEventListener("click", function () {
      if (window.navigator.clipboard) {
        window.navigator.clipboard.writeText(key).then(function () { copy.textContent = t("Copied"); });
      }
    });
    return h("div", { class: "secret-box", role: "status" }, [
      h("strong", { text: label }),
      h("span", { class: "hint", text: t("Copy it now. It will not be shown again.") }),
      h("div", { class: "secret-value" }, [code, copy])
    ]);
  };

  function closeDialog() {
    var dlg = document.querySelector("dialog.modal");
    if (dlg) { dlg.close(); }
  }

  function domainStatsIndex(stats) {
    var index = {};
    stats.forEach(function (s) { index[s.domain] = s; });
    return index;
  }

  function openCreate(onDone) {
    var name = h("input", { class: "input", name: "name", required: true, autocomplete: "off", placeholder: "robot.example.com" });
    var key = h("input", { class: "input font-mono", name: "apiKey", required: true, autocomplete: "off", placeholder: t("client key") });
    var generated = false;
    var generate = h("button", { class: "btn", type: "button", text: t("Generate") });
    generate.addEventListener("click", function () { key.value = LP.randomKey(); generated = true; });
    var multi = h("input", { type: "checkbox", checked: true, name: "multi" });
    var pass = h("input", { type: "checkbox", name: "passthrough" });
    var cidrs = h("textarea", { class: "input", rows: 2, name: "cidrs", placeholder: "10.0.0.0/8, 192.168.1.7" });
    var status = h("div", { class: "msg", role: "status" });
    var fName = LP.field(t("Domain"), name, t("Full name, without http:// or a trailing slash."));

    var form = h("form", { class: "form" }, [
      fName.node,
      h("div", { class: "grid gap-1.5" }, [
        h("span", { class: "text-[12.5px] font-medium text-ink-2", text: t("Client key") }),
        h("div", { class: "flex gap-2" }, [key, generate]),
        h("span", { class: "hint", text: t("The client uses it with -k. Generate one or paste your own.") })
      ]),
      h("label", { class: "checkbox" }, [multi, h("span", { text: t("Allow several connections from the client") })]),
      h("label", { class: "checkbox" }, [pass, h("span", { text: t("TLS passthrough (the service terminates its own TLS)") })]),
      LP.field(t("Allowed networks"), cidrs, t("Empty = anyone. A list of CIDR networks or addresses.")).node,
      status
    ]);

    var submit = h("button", { class: "btn btn-primary", type: "submit", text: t("Create domain") });
    var cancel = h("button", { class: "btn", type: "button", text: t("Cancel") });
    form.appendChild(h("div", { class: "modal-foot -mx-5 -mb-4 mt-2" }, [cancel, submit]));
    var dialog = LP.dialog({ title: t("New domain"), body: [form], actions: [] });
    cancel.addEventListener("click", function () { dialog.close(); });

    form.addEventListener("submit", function (event) {
      event.preventDefault();
      submit.disabled = true;
      LP.api("POST", "/domains", {
        name: name.value.trim(),
        apiKey: key.value,
        allowMultipleConnections: multi.checked,
        passthrough: pass.checked,
        allowedCidrs: LP.listValue(cidrs.value)
      }).then(function (res) {
        submit.disabled = false;
        if (!res.ok) { status.textContent = LP.errorText(res, t("The domain could not be created.")); status.className = "msg msg-error"; return; }
        dialog.close();
        LP.notify("ok", t("Domain created"), name.value.trim());
        // The list is reloaded when the connect dialog closes, not before: a reload now would
        // cancel the dialog while it waits for the server information.
        showConnect(name.value.trim(), key.value, onDone);
      });
    });
  }

  function renderList(root) {
    LP.load(root, function () {
      return Promise.all([LP.api("GET", "/domains"), LP.api("GET", "/stats")]).then(function (all) {
        if (!all[0].ok) { throw new Error("domains"); }
        return { domains: all[0].data, stats: all[1].ok ? all[1].data : [] };
      });
    }, function (d) {
      var index = domainStatsIndex(d.stats);
      var create = h("button", { class: "btn btn-primary", type: "button", text: t("New domain") });
      create.addEventListener("click", function () {
        openCreate(function () { window.location.reload(); });
      });
      root.appendChild(h("div", { class: "page-head" }, [
        h("div", null, [h("h1", { text: t("Domains") }), h("p", { text: t("Published domains, their clients and their traffic.") })]),
        create
      ]));
      root.appendChild(keysSection(d.domains));
      root.appendChild(LP.table({
        text: function (r) { return r.name + " " + (index[r.name] ? index[r.name].status : ""); },
        searchPlaceholder: t("Search domain…"),
        emptyText: t("No domains yet. Create the first one with “New domain”."),
        rows: d.domains,
        columns: [
          { label: t("Domain"), render: function (r) { return h("a", { class: "cell-strong", href: "#/domains/" + encodeURIComponent(r.name), text: r.name }); } },
          { label: t("Status"), render: function (r) { return r.disabled ? LP.badge(t("disabled"), "danger") : LP.domainStatus(index[r.name]); } },
          { label: t("Clients"), num: true, render: function (r) { return String(index[r.name] ? index[r.name].clients : 0); } },
          { label: t("Sessions"), num: true, render: function (r) { return String(index[r.name] ? index[r.name].activeSessions : 0); } },
          { label: t("Intranet ports"), render: function (r) { return (index[r.name] && index[r.name].intranetPorts || []).join(", ") || "—"; } },
          { label: t("Traffic since start"), num: true, render: function (r) { return LP.fmt.bytes(index[r.name] ? index[r.name].bytesSinceStart : 0); } },
          { label: "", render: function (r) { return h("div", { class: "actions" }, [h("a", { class: "btn btn-sm", href: "#/domains/" + encodeURIComponent(r.name), text: t("Open") })]); } }
        ]
      }));
    });
  }

  // toggleButton turns a domain off or on. Turning it off asks first: its client is
  // disconnected and its visitors get 503 until it is enabled again.
  function toggleButton(dom, reload) {
    var off = !dom.disabled;
    var button = h("button", { class: "btn" + (off ? "" : " btn-primary"), type: "button", text: off ? t("Disable domain") : t("Enable domain") });
    button.addEventListener("click", function () {
      var go = function () {
        LP.api("POST", "/domains/" + encodeURIComponent(dom.name) + (off ? "/disable" : "/enable")).then(function (res) {
          if (res.ok) { LP.notify("ok", off ? t("Domain disabled") : t("Domain enabled"), dom.name); reload(); }
          else { LP.notify("error", t("Could not change the domain"), LP.errorText(res)); }
        });
      };
      if (!off) { go(); return; }
      LP.confirm({
        title: t("Disable the domain?"),
        text: t("Its client is disconnected and its visitors get 503 until it is enabled again. Settings and history are kept."),
        confirmLabel: t("Disable"),
        danger: true
      }).then(function (ok) { if (ok) { go(); } });
    });
    return button;
  }



  function renderDetail(root, name) {
    LP.load(root, function () {
      var from = LP.day(-29), to = LP.day(0);
      return Promise.all([
        LP.api("GET", "/domains/" + encodeURIComponent(name)),
        LP.api("GET", "/stats"),
        LP.api("GET", "/domains/" + encodeURIComponent(name) + "/traffic?from=" + from + "&to=" + to),
        LP.api("GET", "/domains/" + encodeURIComponent(name) + "/clients"),
        LP.api("GET", "/domains/" + encodeURIComponent(name) + "/quota"),
        LP.api("GET", "/limits"),
        LP.api("GET", "/domains/" + encodeURIComponent(name) + "/clients/cluster")
      ]).then(function (all) {
        if (!all[0].ok) { throw new Error("domain"); }
        var stats = all[1].ok ? domainStatsIndex(all[1].data)[name] : null;
        return {
          domain: all[0].data,
          stats: stats,
          traffic: all[2].ok ? all[2].data.consumptions || [] : [],
          clients: all[3].ok && Array.isArray(all[3].data) ? all[3].data : [],
          quota: all[4].ok ? all[4].data : null,
          limits: all[5].ok ? all[5].data : null,
          cluster: all[6].ok && all[6].data && all[6].data.clustered ? all[6].data.clients : null
        };
      });
    }, function (d) {
      var dom = d.domain;
      var reload = function () { renderDetail(root, name); };
      var st = d.stats;

      root.appendChild(h("div", { class: "page-head" }, [
        h("div", null, [
          h("p", { class: "mb-1" }, [h("a", { href: "#/domains", text: t("← Domains") })]),
          h("h1", { class: "font-mono", text: dom.name })
        ]),
        h("div", { class: "toolbar-group" }, [
          dom.disabled ? LP.badge(t("disabled"), "danger") : LP.domainStatus(st),
          h("a", { class: "btn", href: "#/visitors/" + encodeURIComponent(dom.name), text: t("Visitor users") }),
          toggleButton(dom, reload)
        ])
      ]));

      root.appendChild(h("div", { class: "grid-metrics" }, [
        LP.metricCard(t("Clients"), String(st ? st.clients : 0), t("client connections")),
        LP.metricCard(t("Active sessions"), String(st ? st.activeSessions : 0), t("open tunnels")),
        LP.metricCard(t("Waiting visitors"), String(st ? st.pendingVisitors : 0), t("pending")),
        LP.metricCard(t("Traffic since start"), LP.fmt.bytes(st ? st.bytesSinceStart : 0), t("sum of the cluster's servers"))
      ]));

      var days = d.traffic.slice().sort(function (a, b) { return String(a.Date).localeCompare(String(b.Date)); });
      var dayItems = days.map(function (c) {
        return { label: String(c.Date).slice(0, 10), value: c.BytesUsed || 0 };
      });
      root.appendChild(h("div", { class: "grid-2" }, [
        h("div", { class: "card" }, [
          h("div", { class: "card-head" }, [h("h2", { text: t("Traffic over the last 30 days") })]),
          dayItems.length ? LP.bars(dayItems) : h("p", { class: "muted", text: t("No traffic recorded in this period.") })
        ]),
        h("div", { class: "card" }, [
          h("div", { class: "card-head" }, [h("h2", { text: t("Information") })]),
          h("dl", { class: "kv" }, [
            h("dt", { text: t("Several connections") }), h("dd", { text: dom.allowMultipleConnections ? t("Yes") : t("No") }),
            h("dt", { text: t("TLS passthrough") }), h("dd", { text: dom.passthrough ? t("Yes") : t("No") }),
            h("dt", { text: t("Visitors") }), h("dd", null, [dom.authLatched ? LP.badge(t("restricted"), "warn") : LP.badge(t("open"), "ok")]),
            h("dt", { text: t("Allowed networks") }), h("dd", { text: (dom.allowedCidrs || []).join(", ") || t("anyone") }),
            h("dt", { text: t("Intranet ports") }), h("dd", { class: "mono", text: (st && st.intranetPorts || []).join(", ") || "—" }),
            h("dt", { text: t("Last connection") }), h("dd", { text: dom.lastConnectedAt ? new Date(dom.lastConnectedAt).toLocaleString() : t("never") }),
            h("dt", { text: t("Last client IP") }), h("dd", { class: "mono", text: dom.lastClientIp || "—" }),
            h("dt", { text: t("Monthly traffic") }), h("dd", { text: monthlyText(d.quota) }),
            h("dt", { text: t("Connection limits") }), h("dd", { text: connectionLimitsText(d.limits) }),
            h("dt", { text: t("Bandwidth") }), h("dd", { text: bandwidthText(dom, d.limits) })
          ])
        ])
      ]));

      root.appendChild(clientsCard(dom, d.clients, reload));
      if (d.cluster) { root.appendChild(clusterClientsCard(d.cluster)); }
      root.appendChild(settingsCard(dom, reload));
      root.appendChild(dangerCard(dom));
    });
  }

  // connectionLimitsText is the server-wide limit on open connections; it applies to every domain.
  function connectionLimitsText(lim) {
    if (!lim) { return t("unavailable"); }
    var ip = lim.connectionsPerIp > 0 ? String(lim.connectionsPerIp) : t("unlimited");
    var dm = lim.connectionsPerDomain > 0 ? String(lim.connectionsPerDomain) : t("unlimited");
    return ip + " " + t("per IP") + ", " + dm + " " + t("per domain") + " (" + t("server-wide") + ")";
  }

  // bandwidthText is the domain's own bandwidth, or the server default it falls back to.
  function bandwidthText(dom, lim) {
    if (dom.bandwidthBytesPerSecond > 0) { return LP.fmt.bytes(dom.bandwidthBytesPerSecond) + "/s"; }
    if (lim && lim.domainBandwidthBytesPerSecond > 0) { return t("server default") + ": " + LP.fmt.bytes(lim.domainBandwidthBytesPerSecond) + "/s"; }
    return t("unlimited");
  }

  // monthlyText says how much of its monthly quota a domain has used; "no quota" when it has none.
  function monthlyText(q) {
    if (!q) { return t("unavailable"); }
    var used = LP.fmt.bytes(q.usedBytes);
    return q.quotaBytes > 0 ? used + " " + t("of") + " " + LP.fmt.bytes(q.quotaBytes) : used + " (" + t("no quota") + ")";
  }

  // formatDuration shows an elapsed time in the largest units that fit: "2d 4h", "3h 10m", "5m 2s".
  function formatDuration(ms) {
    var s = Math.max(0, Math.floor(ms / 1000));
    var d = Math.floor(s / 86400), hh = Math.floor((s % 86400) / 3600), m = Math.floor((s % 3600) / 60);
    if (d) { return d + "d " + hh + "h"; }
    if (hh) { return hh + "h " + m + "m"; }
    if (m) { return m + "m " + (s % 60) + "s"; }
    return s + "s";
  }

  // clientsCard lists the tunnel clients of the domain connected to this server, and can
  // disconnect one. The client reconnects on its own, so this is a way to make it reconnect.
  // clusterClientsCard lists the clients of the domain on every server of the cluster. Only the
  // clients of this server can be disconnected here; the others are disconnected on their own server.
  function clusterClientsCard(clients) {
    var rows = clients.map(function (c) {
      return h("tr", { class: "tr" }, [
        h("td", { class: "td mono", text: c.node }),
        h("td", { class: "td mono", text: c.ip || "—" }),
        h("td", { class: "td", text: new Date(c.connectedAt).toLocaleString() }),
        h("td", { class: "td", text: formatDuration(Date.now() - new Date(c.connectedAt).getTime()) }),
        h("td", { class: "td" }, [c.local ? LP.badge(t("this server"), "accent") : LP.badge(t("another server"), "")])
      ]);
    });
    if (rows.length === 0) {
      rows.push(h("tr", { class: "tr" }, [h("td", { class: "td", colspan: 5, text: t("No client connected to any server of the cluster.") })]));
    }
    return h("div", { class: "card mt-4" }, [
      h("div", { class: "card-head" }, [
        h("div", null, [
          h("h2", { text: t("Connected clients across the cluster") }),
          h("p", { class: "muted text-[13px]", text: t("Every server that reported in the last 20 seconds. A server that stops reporting drops out.") })
        ])
      ]),
      h("table", { class: "table" }, [
        h("thead", null, [h("tr", null, [h("th", { text: t("Server") }), h("th", { text: t("IP") }), h("th", { text: t("Connected since") }), h("th", { text: t("Connected for") }), h("th", { text: t("Where") })])]),
        h("tbody", null, rows)
      ])
    ]);
  }

  function clientsCard(dom, clients, reload) {
    var rows = clients.map(function (c) {
      var kick = h("button", { class: "btn btn-sm btn-danger", type: "button", text: t("Disconnect") });
      kick.addEventListener("click", function () {
        LP.confirm({
          title: t("Disconnect this client?"),
          text: t("The client sees its connection end and tries again. Use this to stop a client you do not recognize, or to make it reconnect."),
          confirmLabel: t("Disconnect"),
          danger: true
        }).then(function (ok) {
          if (!ok) { return; }
          LP.api("POST", "/domains/" + encodeURIComponent(dom.name) + "/clients/" + c.id + "/disconnect").then(function (res) {
            if (res.ok) { LP.notify("ok", t("Client disconnected"), c.address); reload(); }
            else { LP.notify("error", t("Could not disconnect it"), LP.errorText(res)); }
          });
        });
      });
      return h("tr", { class: "tr" }, [
        h("td", { class: "td mono", text: c.address }),
        h("td", { class: "td mono", text: c.ip || "—" }),
        h("td", { class: "td", text: new Date(c.connectedAt).toLocaleString() }),
        h("td", { class: "td", text: formatDuration(Date.now() - new Date(c.connectedAt).getTime()) }),
        h("td", { class: "td text-right" }, [kick])
      ]);
    });
    if (rows.length === 0) {
      rows.push(h("tr", { class: "tr" }, [h("td", { class: "td", colspan: 5, text: t("No client connected to this server.") })]));
    }
    return h("div", { class: "card mt-4" }, [
      h("div", { class: "card-head" }, [
        h("div", null, [
          h("h2", { text: t("Connected clients") }),
          h("p", { class: "muted text-[13px]", text: t("Clients connected to this server. Other servers of the cluster list their own.") })
        ])
      ]),
      h("table", { class: "table" }, [
        h("thead", null, [h("tr", null, [h("th", { text: t("Address") }), h("th", { text: t("IP") }), h("th", { text: t("Connected since") }), h("th", { text: t("Connected for") }), h("th", null)])]),
        h("tbody", null, rows)
      ])
    ]);
  }

  function settingsCard(dom, reload) {
    var multi = h("input", { type: "checkbox", checked: dom.allowMultipleConnections });
    var pass = h("input", { type: "checkbox", checked: dom.passthrough, disabled: dom.authLatched });
    var cidrs = h("textarea", { class: "input", rows: 2, text: (dom.allowedCidrs || []).join(", ") });
    var bandwidth = h("input", { class: "input font-mono", type: "number", min: "0", step: "1", value: String(dom.bandwidthBytesPerSecond || 0), name: "bandwidth" });
    var quota = h("input", { class: "input font-mono", type: "number", min: "0", step: "1", value: String(dom.monthlyQuotaBytes || 0), name: "quota" });
    var status = h("div", { class: "msg", role: "status" });
    var save = h("button", { class: "btn btn-primary", type: "submit", text: t("Save changes") });
    var form = h("form", { class: "form" }, [
      h("label", { class: "checkbox" }, [multi, h("span", { text: t("Allow several connections from the client") })]),
      h("label", { class: "checkbox" }, [pass, h("span", { text: dom.authLatched ? t("TLS passthrough (cannot be turned on while visitors are restricted)") : t("TLS passthrough") })]),
      LP.field(t("Allowed networks"), cidrs, t("Empty = anyone.")).node,
      LP.field(t("Bandwidth, bytes per second"), bandwidth, t("0 = server default.")).node,
      LP.field(t("Monthly quota, bytes"), quota, t("0 = server default.")).node,
      // With passthrough the server cannot read the requests, so it cannot limit or audit them.
      dom.passthrough ? h("p", { class: "muted text-[13px] border-l-2 border-line pl-3", role: "note", text: t("Passthrough: this server cannot see the HTTP requests inside the encrypted connection, so it limits connections only, not requests, and records no request content. If you need per-request limits or audit, put a reverse proxy that terminates TLS (for example nginx) in front of the service, and manage them there.") }) : null,
      h("div", { class: "flex items-center justify-between gap-3" }, [status, save])
    ]);
    form.addEventListener("submit", function (event) {
      event.preventDefault();
      // Only the fields that changed are sent.
      var body = {};
      if (multi.checked !== dom.allowMultipleConnections) { body.allowMultipleConnections = multi.checked; }
      if (!dom.authLatched && pass.checked !== dom.passthrough) { body.passthrough = pass.checked; }
      var list = LP.listValue(cidrs.value);
      if (JSON.stringify(list) !== JSON.stringify(dom.allowedCidrs || [])) { body.allowedCidrs = list; }
      var bw = bandwidth.value.trim() === "" ? NaN : Number(bandwidth.value);
      var qt = quota.value.trim() === "" ? NaN : Number(quota.value);
      if (!Number.isInteger(bw) || bw < 0 || !Number.isInteger(qt) || qt < 0) {
        status.textContent = t("Bandwidth and quota must be whole numbers, 0 or more."); status.className = "msg msg-error"; return;
      }
      if (bw !== (dom.bandwidthBytesPerSecond || 0)) { body.bandwidthBytesPerSecond = bw; }
      if (qt !== (dom.monthlyQuotaBytes || 0)) { body.monthlyQuotaBytes = qt; }
      if (Object.keys(body).length === 0) { status.textContent = t("Nothing to save."); status.className = "msg"; return; }
      save.disabled = true;
      LP.api("PATCH", "/domains/" + encodeURIComponent(dom.name), body).then(function (res) {
        save.disabled = false;
        if (!res.ok) { status.textContent = LP.errorText(res); status.className = "msg msg-error"; return; }
        LP.notify("ok", t("Settings saved"), dom.name);
        reload();
      });
    });

    var restrict = null;
    if (!dom.authLatched) {
      restrict = h("button", { class: "btn", type: "button", text: t("Require visitor credentials") });
      restrict.addEventListener("click", function () {
        LP.confirm({
          title: t("Require visitor credentials?"),
          text: t("Every visitor must present a visitor user's signature or a token. The domain needs at least one visitor user or token, and cannot use TLS passthrough."),
          confirmLabel: t("Require credentials"),
          danger: true
        }).then(function (ok) {
          if (!ok) { return; }
          LP.api("PATCH", "/domains/" + encodeURIComponent(dom.name), { authLatched: true }).then(function (res) {
            if (res.ok) { LP.notify("ok", t("Visitors must present credentials"), dom.name); reload(); }
            else { LP.notify("error", t("Could not require credentials"), LP.errorText(res)); }
          });
        });
      });
    } else {
      restrict = h("button", { class: "btn", type: "button", text: t("Remove visitor restriction") });
      restrict.addEventListener("click", function () {
        LP.confirm({
          title: t("Remove the restriction?"),
          text: t("Visitors will be able to enter without credentials. Only do this if you no longer need the protection."),
          confirmLabel: t("Remove restriction"),
          danger: true
        }).then(function (ok) {
          if (!ok) { return; }
          LP.api("PATCH", "/domains/" + encodeURIComponent(dom.name), { authLatched: false }).then(function (res) {
            if (res.ok) { LP.notify("ok", t("Restriction removed"), dom.name); reload(); }
            else { LP.notify("error", t("Could not remove it"), LP.errorText(res)); }
          });
        });
      });
    }

    return h("div", { class: "card mt-4" }, [
      h("div", { class: "card-head" }, [h("h2", { text: t("Domain settings") }), restrict]),
      form,
      keyCard(dom, reload)
    ]);
  }

  // clientInstructions writes what a client needs for a domain. It mirrors admin.ClientInstructions.
  function clientInstructions(domain, key, info) {
    var ref = /^v/.test(info.version || "") ? info.version : "main";
    var server = "https://" + info.tunnelHost + ":" + info.publicPort;
    return "1. On the client machine, install the client:\n" +
      "     curl -fsSL https://raw.githubusercontent.com/onnasoft/lipstick/" + ref + "/install.sh | sudo sh -s -- client\n\n" +
      "2. Register the domain. The client shows the fingerprint of the server's certificate and asks\n" +
      "   you to accept it. Check it against /etc/lipstick/certs/server.crt on this server first:\n" +
      "     sudo lipstick-client add -d " + domain + " -k " + key + " -s " + server + " -p 127.0.0.1:8082\n" +
      "     lipstick-client list\n";
  }

  // showConnect shows the key of a new domain and the commands that connect a client with it.
  function showConnect(domain, key, onClose) {
    LP.api("GET", "/server").then(function (res) {
      var info = res.ok ? res.data : { version: "", tunnelHost: "", publicPort: 5050 };
      LP.dialog({
        title: t("Connect a client to {domain}", { domain: domain }),
        body: [LP.keyBox(t("Key of {domain}", { domain: domain }), key),
          h("pre", { class: "font-mono text-[12px] whitespace-pre-wrap break-all", text: clientInstructions(domain, key, info) }),
          h("p", { class: "muted", text: t("The key is shown only now. Keep it: the client needs it.") })],
        actions: [h("button", { class: "btn btn-primary", type: "button", text: t("Done"), on: { click: function () { closeDialog(); } } })],
        // Runs on any close (Done, Escape or the backdrop), after the dialog is gone.
        onClose: function () { if (onClose) { onClose(); } }
      });
    });
  }

  // keysSection lists the client keys: how many there are, the short form of each one, when it was
  // last used, and a way to revoke it. A domain made before the short form existed shows no hint.
  function keysSection(domains) {
    var used = function (r) { return r.lastConnectedAt ? new Date(r.lastConnectedAt).toLocaleString() : t("never"); };
    var revokeOf = function (r) {
      var button = h("button", { class: "btn btn-sm btn-danger", type: "button", text: t("Revoke key") });
      button.addEventListener("click", function () {
        LP.confirm({
          title: t("Revoke the client key of {domain}?", { domain: r.name }),
          text: t("The client is disconnected and cannot connect until you set a new key."),
          confirmLabel: t("Revoke key"),
          danger: true,
          typeToConfirm: r.name
        }).then(function (ok) {
          if (!ok) { return; }
          LP.api("POST", "/domains/" + encodeURIComponent(r.name) + "/key/revoke").then(function (res) {
            if (res.ok) { LP.notify("ok", t("Key revoked"), r.name); window.location.reload(); }
            else { LP.notify("error", t("Could not revoke the key"), LP.errorText(res)); }
          });
        });
      });
      return h("div", { class: "actions" }, [button]);
    };
    var wrap = h("div", { class: "mb-6" }, [
      h("h2", { class: "text-[15px] font-semibold", text: t("Client keys: {n}", { n: domains.length }) }),
      h("p", { class: "muted text-[13px]", text: t("Each domain has one key. Only its first and last characters are shown.") })
    ]);
    wrap.appendChild(LP.table({
      text: function (r) { return r.name + " " + (r.keyHint || ""); },
      searchPlaceholder: t("Search key…"),
      emptyText: t("No client keys yet."),
      rows: domains,
      columns: [
        { label: t("Domain"), render: function (r) { return h("span", { class: "cell-strong", text: r.name }); } },
        { label: t("Key"), render: function (r) { return h("code", { class: "font-mono", text: r.keyHint || "—" }); } },
        { label: t("Last used"), render: function (r) { return h("span", { text: used(r) }); } },
        { label: "", render: revokeOf }
      ]
    }));
    return wrap;
  }

  function keyCard(dom, reload) {
    var key = h("input", { class: "input font-mono", autocomplete: "off", placeholder: t("new client key") });
    var gen = h("button", { class: "btn", type: "button", text: t("Generate") });
    // The preview shows the commands for the key typed or generated here. It is not saved until
    // Change key is confirmed, so the note under it says so.
    var info = null;
    var preview = h("div", { class: "mt-3 hidden" }, [
      h("p", { class: "muted mb-1 text-[13px]", text: t("The client uses this key after you save it with Change key.") }),
      h("pre", { class: "font-mono text-[12px] whitespace-pre-wrap break-all", name: "preview" })
    ]);
    var showPreview = function () {
      var text = (info && key.value.length >= 32) ? clientInstructions(dom.name, key.value, info) : "";
      preview.classList.toggle("hidden", text === "");
      preview.querySelector("pre").textContent = text;
    };
    LP.api("GET", "/server").then(function (res) { if (res.ok) { info = res.data; showPreview(); } });
    key.addEventListener("input", showPreview);
    gen.addEventListener("click", function () { key.value = LP.randomKey(); showPreview(); });
    var change = h("button", { class: "btn", type: "button", text: t("Change key") });
    change.addEventListener("click", function () {
      if (key.value.length < 32) { LP.notify("error", t("Key too short"), t("Use at least 32 characters.")); return; }
      LP.confirm({
        title: t("Change the client key?"),
        text: t("The client will disconnect and need the new key. Update its configuration before you confirm."),
        confirmLabel: t("Change key"),
        danger: true
      }).then(function (ok) {
        if (!ok) { return; }
        var value = key.value;
        LP.api("PATCH", "/domains/" + encodeURIComponent(dom.name), { apiKey: value }).then(function (res) {
          if (!res.ok) { LP.notify("error", t("Could not change the key"), LP.errorText(res)); return; }
          key.value = "";
          showConnect(dom.name, value, reload);
        });
      });
    });
    var revoke = h("button", { class: "btn btn-danger", type: "button", text: t("Revoke key") });
    revoke.addEventListener("click", function () {
      LP.confirm({
        title: t("Revoke the client key of {domain}?", { domain: dom.name }),
        text: t("The client is disconnected and cannot connect until you set a new key. Visitors get 502 meanwhile."),
        confirmLabel: t("Revoke key"),
        danger: true,
        typeToConfirm: dom.name
      }).then(function (ok) {
        if (!ok) { return; }
        LP.api("POST", "/domains/" + encodeURIComponent(dom.name) + "/key/revoke").then(function (res) {
          if (res.ok) { LP.notify("ok", t("Key revoked"), dom.name); reload(); }
          else { LP.notify("error", t("Could not revoke the key"), LP.errorText(res)); }
        });
      });
    });
    return h("div", { class: "section mt-2 border-t border-line pt-4" }, [
      h("h2", { class: "mb-1", text: t("Client key") }),
      h("p", { class: "muted mb-3 text-[13px]", text: t("Changing it disconnects the client until it uses the new key.") }),
      h("div", { class: "flex flex-wrap gap-2" }, [key, gen, change, revoke]),
      preview
    ]);
  }

  function dangerCard(dom) {
    var remove = h("button", { class: "btn btn-danger", type: "button", text: t("Delete domain") });
    remove.addEventListener("click", function () {
      LP.confirm({
        title: t("Delete {domain}?", { domain: dom.name }),
        text: t("Its clients are disconnected and its visitor users are removed. This cannot be undone."),
        confirmLabel: t("Delete domain"),
        typeToConfirm: dom.name
      }).then(function (ok) {
        if (!ok) { return; }
        LP.api("DELETE", "/domains/" + encodeURIComponent(dom.name)).then(function (res) {
          if (res.ok) { LP.notify("ok", t("Domain deleted"), dom.name); window.location.hash = "#/domains"; }
          else { LP.notify("error", t("Could not delete it"), LP.errorText(res)); }
        });
      });
    });
    return h("div", { class: "card mt-4 border-danger/40" }, [
      h("div", { class: "card-head" }, [
        h("div", null, [h("h2", { text: t("Danger zone") }), h("p", { class: "muted text-[13px]", text: t("Deleting a domain disconnects its clients.") })]),
        remove
      ])
    ]);
  }

  LP.metricCard = function (label, value, sub) {
    return h("div", { class: "card" }, [
      h("div", { class: "metric-label", text: label }),
      h("div", { class: "metric-value", text: value }),
      h("div", { class: "metric-sub", text: sub })
    ]);
  };

  LP.screens.domains = {
    title: "Domains",
    render: function (root, params) {
      if (params[0]) { renderDetail(root, params[0]); } else { renderList(root); }
    }
  };
})();
