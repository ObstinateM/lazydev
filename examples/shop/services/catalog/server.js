// The catalog is set up with config.json only.
import { readFileSync } from 'node:fs';
import { createServer } from 'node:http';

const { port, discount } = JSON.parse(readFileSync(new URL('config.json', import.meta.url)));

const products = [
  { id: 'mug', name: 'Coffee mug', cents: 1200 },
  { id: 'notebook', name: 'Notebook', cents: 800 },
  { id: 'backpack', name: 'Backpack', cents: 6400 },
].map((product) => ({ ...product, cents: Math.round(product.cents * (1 - discount / 100)) }));

createServer((request, response) => {
  const product = products.find(({ id }) => request.url === `/products/${id}`);

  if (request.url === '/products') {
    send(response, 200, { from: 'local', discount, products });
  } else if (product) {
    send(response, 200, product);
  } else {
    send(response, 404, { from: 'local', error: 'not found' });
  }
}).listen(port, 'localhost', () => console.log(`catalog listens on port ${port}, discount ${discount} %`));

function send(response, status, body) {
  // The page comes from another port, so the browser asks for the last header.
  response.writeHead(status, { 'content-type': 'application/json', 'access-control-allow-origin': '*' });
  response.end(JSON.stringify(body));
}
