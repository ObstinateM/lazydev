// Billing is set up with variables only.
import { createServer } from 'node:http';

const { PORT, INVOICE_PREFIX } = process.env;
const VAT_RATE = Number(process.env.VAT_RATE);

createServer((request, response) => {
  const url = new URL(request.url, 'http://localhost');
  const [, invoice] = url.pathname.match(/^\/invoices\/(\d+)$/) ?? [];

  if (url.pathname === '/terms') {
    send(response, 200, { from: 'local', prefix: INVOICE_PREFIX, vatRate: VAT_RATE, days: 30 });
  } else if (invoice) {
    const cents = Number(url.searchParams.get('cents'));
    const total = Math.round(cents * (1 + VAT_RATE / 100));
    send(response, 200, { from: 'local', number: `${INVOICE_PREFIX}-${invoice}`, total });
  } else {
    send(response, 404, { from: 'local', error: 'not found' });
  }
}).listen(PORT, 'localhost', () => console.log(`billing listens on port ${PORT}`));

function send(response, status, body) {
  response.writeHead(status, { 'content-type': 'application/json' });
  response.end(JSON.stringify(body));
}
