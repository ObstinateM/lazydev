// Orders is set up with both: variables for the database and the logs, and
// config.json for its port and the addresses of the other services.
import { readFileSync } from 'node:fs';
import { createServer } from 'node:http';
import pg from 'pg';

const { DATABASE_URL, LOG_LEVEL } = process.env;
const { port, catalog, billing } = JSON.parse(readFileSync(new URL('config.json', import.meta.url)));

const database = new pg.Pool({ connectionString: DATABASE_URL });
// Without this, the end of the database would end this service too.
database.on('error', (error) => console.error(`database: ${error.message}`));

createServer(async (request, response) => {
  const url = new URL(request.url, 'http://localhost');
  try {
    if (url.pathname === '/health') {
      await query('select 1');
      send(response, 200, { from: 'local' });
    } else if (url.pathname === '/orders' && request.method === 'GET') {
      send(response, 200, { from: 'local', orders: await lastOrders() });
    } else if (url.pathname === '/orders' && request.method === 'POST') {
      send(response, 201, await placeOrder(url.searchParams.get('product')));
    } else {
      send(response, 404, { from: 'local', error: 'not found' });
    }
  } catch (error) {
    console.error(`${request.method} ${request.url}: ${error.message}`);
    send(response, 500, { from: 'local', error: error.message });
  }
}).listen(port, 'localhost', () => console.log(`orders listens on port ${port}, log level ${LOG_LEVEL}`));

async function lastOrders() {
  const { rows } = await query('select id, product, cents from orders order by id desc limit 5');
  return Promise.all(rows.map(async (order) => ({ ...order, invoice: await invoiceOf(order) })));
}

async function invoiceOf({ id, cents }) {
  // An order without its invoice is better than no order at all.
  return getJson(`${billing.url}/invoices/${id}?cents=${cents}`).catch(() => null);
}

async function placeOrder(id) {
  const { name, cents } = await getJson(`${catalog.url}/products/${encodeURIComponent(id)}`);
  const { rows } = await query('insert into orders (product, cents) values ($1, $2) returning *', [name, cents]);
  console.log(`order ${rows[0].id}: ${name}`);
  return rows[0];
}

async function getJson(url) {
  const response = await fetch(url, { signal: AbortSignal.timeout(2000) });
  if (!response.ok) throw new Error(`${url} answered ${response.status}`);
  return response.json();
}

function query(text, values) {
  if (LOG_LEVEL === 'debug') console.log(`sql: ${text}`);
  return database.query(text, values);
}

function send(response, status, body) {
  // The page comes from another port, so the browser asks for the last header.
  response.writeHead(status, { 'content-type': 'application/json', 'access-control-allow-origin': '*' });
  response.end(JSON.stringify(body));
}
