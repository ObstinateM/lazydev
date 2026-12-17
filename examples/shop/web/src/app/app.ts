import { CurrencyPipe } from '@angular/common';
import { Component, DestroyRef, inject } from '@angular/core';

import { environment } from '../environments/environment';
import { ApiPanel } from './api-panel';
import { Shop } from './shop';

@Component({
  selector: 'app-root',
  imports: [ApiPanel, CurrencyPipe],
  templateUrl: './app.html',
  styleUrl: './app.css',
})
export class App {
  protected readonly shop = inject(Shop);
  protected readonly urls = environment;

  constructor() {
    // So that a switch in LazyDev shows here without a click.
    const timer = setInterval(() => this.shop.refresh(), 2000);
    inject(DestroyRef).onDestroy(() => clearInterval(timer));
  }
}
