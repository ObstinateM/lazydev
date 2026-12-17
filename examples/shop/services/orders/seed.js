// LazyDev runs this once, when the database is new. See "seed" in lazydev.yaml.
import pg from 'pg';

const database = new pg.Client({ connectionString: process.env.DATABASE_URL });
await database.connect();

// All or nothing: after a failure, the next start can run this file again.
await database.query('begin');
await database.query(`
  create table orders (
    id serial primary key,
    product text not null,
    cents integer not null
  )`);
const { rowCount } = await database.query(`
  insert into orders (product, cents) values
    ('Coffee mug', 1200),
    ('Backpack', 6400),
    ('Notebook', 800)`);
await database.query('commit');
console.log(`table orders created, with ${rowCount} orders`);

await database.end();
