import { httpResource, HttpClient } from '@angular/common/http';
import { inject, Service } from '@angular/core';

import { environment } from '../environments/environment';

/** Every answer says who gave it: "local" or "integration". */
export interface Answer {
  from: string;
}

export interface Catalog extends Answer {
  discount: number;
  products: { id: string; name: string; cents: number }[];
}

export interface Orders extends Answer {
  orders: {
    id: number;
    product: string;
    cents: number;
    invoice: (Answer & { number: string; total: number }) | null;
  }[];
}

export interface Terms extends Answer {
  prefix: string;
  vatRate: number;
  days: number;
}

/** The three APIs, at the addresses that LazyDev wrote in the environment. */
@Service()
export class Shop {
  private readonly http = inject(HttpClient);

  readonly catalog = httpResource<Catalog>(() => `${environment.catalogUrl}/products`);
  readonly orders = httpResource<Orders>(() => `${environment.ordersUrl}/orders`);
  readonly terms = httpResource<Terms>(() => `${environment.billingUrl}/terms`);

  refresh() {
    this.catalog.reload();
    this.orders.reload();
    this.terms.reload();
  }

  order(product: string) {
    this.http
      .post(`${environment.ordersUrl}/orders`, null, { params: { product } })
      .subscribe({ next: () => this.orders.reload(), error: (error) => console.error(error) });
  }
}
