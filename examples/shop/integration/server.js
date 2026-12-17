// This process stands in for the integration environment of a company: the same
// three services, deployed behind one address. In a real project this folder
// does not exist, and the remotes of lazydev.yaml are the addresses of servers.
import { createServer } from 'node:http';

const { PORT } = process.env;
const from = 'integration';

const products = [
  { id: 'mug', name: 'Coffee mug', cents: 1250 },
  { id: 'notebook', name: 'Notebook', cents: 850 },
  { id: 'backpack', name: 'Backpack', cents: 6900 },
  { id: 'umbrella', name: 'Umbrella', cents: 2400 },
];
const orders = [
  { id: 5012, product: 'Umbrella', cents: 2400 },
  { id: 5011, product: 'Coffee mug', cents: 1250 },
];
const invoice = (id, cents) => ({ from, number: `INT-${id}`, total: Math.round(cents * 1.2) });

const routes = {
  'GET /catalog/products': () => ({ from, discount: 0, products }),
  'GET /catalog/products/:id': (id) => products.find((product) => product.id === id),
  'GET /orders/orders': () => ({
    from,
    orders: orders.slice(0, 5).map((order) => ({ ...order, invoice: invoice(order.id, order.cents) })),
  }),
  'POST /orders/orders': (_, query) => {
    const product = products.find(({ id }) => id === query.get('product'));
    if (!product) return undefined;
    orders.unshift({ id: orders[0].id + 1, product: product.name, cents: product.cents });
    return orders[0];
  },
  'GET /billing/terms': () => ({ from, prefix: 'INT', vatRate: 20, days: 30 }),
  'GET /billing/invoices/:id': (id, query) => invoice(id, Number(query.get('cents'))),
};

createServer((request, response) => {
  const url = new URL(request.url, 'http://localhost');
  const [, service, collection, id] = url.pathname.split('/');
  const route = routes[`${request.method} /${service}/${collection}${id ? '/:id' : ''}`];
  const body = route?.(id, url.searchParams);

  // As in real life, not every team allows the pages of localhost. Billing does
  // not, so a browser refuses its answers: see web/proxy.lazydev.json.tmpl.
  if (service !== 'billing') response.setHeader('access-control-allow-origin', '*');
  response.writeHead(body ? 200 : 404, { 'content-type': 'application/json' });
  response.end(JSON.stringify(body ?? { from, error: 'not found' }));
  console.log(`${request.method} ${request.url}`);
}).listen(PORT, 'localhost', () => console.log(`integration listens on port ${PORT}`));
