// The login form, and the steps after the password for a superuser: a code from the authenticator app
// (or a recovery code), or, the first time, the setup of the app. The server sets the session cookie
// on each answer, so the script never sees a token. X-Lipstick-CSRF is required by the server for
// cookie requests: a page on another site cannot add it.
(function () {
  "use strict";
  var LP = window.LP;
  var t = LP.t;
  var form = document.getElementById("login-form");
  var message = document.getElementById("login-error");
  var submit = document.getElementById("login-submit");
  var card = document.querySelector(".login-card");

  function post(path, body) {
    return fetch(path, {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json", "X-Lipstick-CSRF": "1" },
      body: JSON.stringify(body || {})
    }).then(function (response) {
      return response.json().catch(function () { return {}; }).then(function (data) {
        return { ok: response.ok, status: response.status, data: data };
      });
    }, function () {
      return { ok: false, status: 0, data: { error: t("No connection to the server.") } };
    });
  }

  function clearStep() {
    var old = document.getElementById("login-step");
    if (old) { old.remove(); }
  }

  function step(children) {
    clearStep();
    var box = document.createElement("form");
    box.id = "login-step";
    box.className = "form";
    children.forEach(function (c) { box.appendChild(c); });
    card.appendChild(box);
    return box;
  }

  function label(text, input) {
    var l = document.createElement("label");
    l.className = "field";
    var s = document.createElement("span");
    s.textContent = text;
    l.appendChild(s);
    l.appendChild(input);
    return l;
  }

  function input(attrs) {
    var i = document.createElement("input");
    i.className = "input";
    Object.keys(attrs).forEach(function (k) { i.setAttribute(k, attrs[k]); });
    return i;
  }

  function button(text, type) {
    var b = document.createElement("button");
    b.className = "btn btn-primary";
    b.type = type || "button";
    b.textContent = text;
    return b;
  }

  function errorLine() {
    var e = document.createElement("div");
    e.className = "msg msg-error";
    e.setAttribute("role", "alert");
    return e;
  }

  function secondFactor() {
    form.hidden = true;
    var code = input({ name: "code", autocomplete: "one-time-code", inputmode: "text", required: "", autofocus: "" });
    var err = errorLine();
    var go = button(t("Continue"), "submit");
    var title = document.createElement("h2");
    title.textContent = t("Second factor");
    var box = step([
      title,
      label(t("Code from the authenticator app, or a recovery code"), code),
      go, err
    ]);
    box.addEventListener("submit", function (event) {
      event.preventDefault();
      go.disabled = true;
      post("/login/second-factor", { code: code.value.trim() }).then(function (res) {
        if (res.ok) { window.location.reload(); return; }
        err.textContent = res.status === 429 ? t("Too many attempts. Wait a few minutes.") : (res.data.error || t("The code is not valid."));
        go.disabled = false;
        code.value = "";
      });
    });
  }

  function enroll() {
    form.hidden = true;
    var err = errorLine();
    var holder = document.createElement("div");
    var h = document.createElement("h2");
    h.textContent = t("Set up the second factor");
    var lead = document.createElement("p");
    lead.className = "muted";
    lead.textContent = t("Superuser accounts sign in with a code from an authenticator app. Add this account to the app, then enter the code it shows.");
    var qrBox = document.createElement("p");
    qrBox.className = "text-center";
    var qrImage = document.createElement("img");
    qrImage.alt = t("QR code for the authenticator app");
    qrImage.width = 220;
    qrImage.height = 220;
    qrImage.className = "mx-auto rounded bg-white p-2";
    qrBox.appendChild(qrImage);
    var secretLine = document.createElement("code");
    secretLine.className = "block break-all";
    var addressLine = document.createElement("code");
    addressLine.className = "block break-all text-[12px]";
    holder.appendChild(lead);
    holder.appendChild(qrBox);
    holder.appendChild(label(t("Secret, to type into the app"), secretLine));
    holder.appendChild(label(t("Address, if the app takes one"), addressLine));
    var code = input({ name: "code", autocomplete: "one-time-code", inputmode: "numeric", required: "", maxlength: "6" });
    var go = button(t("Confirm"), "submit");
    var box = step([h, holder, label(t("Code from the app"), code), go, err]);
    post("/account/2fa/enroll/start").then(function (res) {
      if (!res.ok) { err.textContent = res.data.error || t("Could not start the setup."); return; }
      secretLine.textContent = res.data.secret;
      addressLine.textContent = res.data.otpauthUri;
      if (res.data.qrCode) {
        qrImage.src = res.data.qrCode;
      } else {
        qrBox.remove();
      }
    });
    box.addEventListener("submit", function (event) {
      event.preventDefault();
      go.disabled = true;
      post("/account/2fa/enroll/confirm", { code: code.value.trim() }).then(function (res) {
        if (!res.ok) {
          err.textContent = res.status === 429 ? t("Too many attempts. Wait a few minutes.") : (res.data.error || t("The code is not valid."));
          go.disabled = false;
          code.value = "";
          return;
        }
        showRecoveryCodes(res.data.recoveryCodes || []);
      });
    });
  }

  // showRecoveryCodes shows the codes once. The panel opens after the user has kept them.
  function showRecoveryCodes(codes) {
    var h = document.createElement("h2");
    h.textContent = t("Recovery codes");
    var lead = document.createElement("p");
    lead.className = "muted";
    lead.textContent = t("Each code signs you in once, in place of an app code. They are shown only now: keep them somewhere safe.");
    var list = document.createElement("pre");
    list.className = "block font-mono text-[13px]";
    list.textContent = codes.join("\n");
    var done = button(t("I have saved them. Open the panel"));
    done.addEventListener("click", function () { window.location.reload(); });
    step([h, lead, list, done]);
  }

  form.addEventListener("submit", function (event) {
    event.preventDefault();
    message.textContent = "";
    submit.disabled = true;
    submit.textContent = t("Signing in…");
    var body = { username: form.username.value, password: form.password.value };
    form.password.value = "";
    post("/web/login", body).then(function (res) {
      if (res.ok && res.data.step === "second_factor") { secondFactor(); return; }
      if (res.ok && res.data.step === "enroll") { enroll(); return; }
      if (res.ok) { window.location.reload(); return; }
      message.textContent = res.status === 429
        ? t("Too many attempts. Wait a few minutes.")
        : (res.data.error || t("Could not sign in."));
      reset();
    });
  });

  function reset() {
    submit.disabled = false;
    submit.textContent = t("Sign in");
  }
})();
