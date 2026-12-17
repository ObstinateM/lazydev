import { HttpResourceRef } from '@angular/common/http';
import { Component, computed, input } from '@angular/core';

import { Answer } from './shop';

/** The frame around what one API answers, with where the answer came from. */
@Component({
  selector: 'app-api-panel',
  host: { '[attr.data-from]': 'from()' },
  template: `
    <header>
      <h2>{{ name() }}</h2>
      <p class="from">
        @switch (from()) {
          @case ('local') { <span aria-hidden="true">●</span> local }
          @case ('integration') { <span aria-hidden="true">◇</span> integration }
          @default { <span aria-hidden="true">✗</span> no answer }
        }
      </p>
    </header>
    <p class="url">{{ url() }}</p>
    <ng-content />
  `,
  styleUrl: './api-panel.css',
})
export class ApiPanel {
  readonly name = input.required<string>();
  readonly url = input.required<string>();
  readonly api = input.required<HttpResourceRef<Answer | undefined>>();

  protected readonly from = computed(() => (this.api().hasValue() ? this.api().value()!.from : 'nobody'));
}
