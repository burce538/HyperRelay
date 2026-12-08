const http = require('node:http');
const { createHash } = require('node:crypto');
const { appendFileSync } = require('node:fs');
const path = require('node:path');

const master = new URL(process.env.CONSOLE_TEST_BASE);
const gateway = new URL(process.env.CONSOLE_TEST_GATEWAY);
const secret = process.env.CONSOLE_TEST_PAYMENT_SECRET;
const folder = process.argv[2];
if ([master, gateway].some(url => url.protocol !== 'http:' || url.hostname !== '127.0.0.1') ||
    !secret || folder !== process.env.CONSOLE_TEST_ARTIFACTS) {
  throw new Error('Integration fixtures must use isolated loopback services');
}

function sign(params) {
  const fields = [...params].filter(([name, value]) => name !== 'sign' && name !== 'sign_type' && value)
    .sort(([a], [b]) => a < b ? -1 : a === b ? 0 : 1);
  return createHash('md5').update(fields.map(([name, value]) => name + '=' + value).join('&') + secret).digest('hex');
}

http.createServer(async (req, res) => {
  const url = new URL(req.url, gateway);
  try {
    if (url.pathname === '/health') { res.end('ok'); return; }
    if (req.method === 'POST' && /^\/bot[\d]+:[A-Za-z0-9_-]+\/sendMessage$/.test(url.pathname)) {
      const chunks = [];
      for await (const chunk of req) chunks.push(chunk);
      const message = JSON.parse(Buffer.concat(chunks));
      appendFileSync(path.join(folder, 'telegram-delivery.jsonl'), JSON.stringify(message) + '\n');
      res.setHeader('Content-Type', 'application/json');
      res.end('{"ok":true,"result":{"message_id":1}}');
      return;
    }
    if (url.pathname === '/submit.php') {
      const checkout = url.searchParams;
      const notify = new URL(checkout.get('notify_url'));
      if (notify.origin !== master.origin || notify.pathname !== '/api/v1/payment/epay/notify' ||
          checkout.get('sign') !== sign(checkout)) {
        res.writeHead(400).end('invalid checkout');
        return;
      }
      const callback = new URLSearchParams({
        out_trade_no: checkout.get('out_trade_no'), pid: checkout.get('pid'), money: checkout.get('money'),
        trade_no: 'sandbox-' + checkout.get('out_trade_no'), trade_status: 'TRADE_SUCCESS', sign_type: 'MD5',
      });
      callback.set('sign', sign(callback));
      const response = await fetch(notify, { method: 'POST', body: callback, signal: AbortSignal.timeout(4000) });
      res.writeHead(response.status).end(await response.text());
      return;
    }
    res.writeHead(404).end('not found');
  } catch {
    res.writeHead(500).end('fixture error');
  }
}).listen(Number(gateway.port), gateway.hostname);
