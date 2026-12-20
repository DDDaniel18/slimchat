// Dev aid: drive the demo window over the DevTools protocol.
// Start the demo with SLIMCHAT_BROWSER_ARGS="... --remote-debugging-port=9333".
//   node tools/cdp.mjs eval "<js>"       prints the result
//   node tools/cdp.mjs shot <out.png>    screenshot of the page
const [, , cmd, arg] = process.argv;
const targets = await (await fetch('http://127.0.0.1:9333/json')).json();
const page = targets.find(t => t.type === 'page');
const ws = new WebSocket(page.webSocketDebuggerUrl);
await new Promise(r => ws.addEventListener('open', r));
let id = 0;
const call = (method, params = {}) => new Promise((res, rej) => {
  const my = ++id;
  ws.addEventListener('message', function h(e) {
    const m = JSON.parse(e.data);
    if (m.id !== my) return;
    ws.removeEventListener('message', h);
    m.error ? rej(new Error(m.error.message)) : res(m.result);
  });
  ws.send(JSON.stringify({ id: my, method, params }));
});
if (cmd === 'eval') {
  const r = await call('Runtime.evaluate', { expression: arg, awaitPromise: true, returnByValue: true });
  console.log(JSON.stringify(r.result.value ?? r.exceptionDetails?.exception?.description ?? null));
} else if (cmd === 'shot') {
  const r = await call('Page.captureScreenshot', { format: 'png' });
  (await import('node:fs')).writeFileSync(arg, Buffer.from(r.data, 'base64'));
  console.log(arg);
}
ws.close();
