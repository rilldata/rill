/**
 * Tells a chart provider whether a data query is the newest it created.
 *
 * svelte-query subscribes a query to its options for good once it is created, so the options
 * callback of a query built for an earlier spec keeps running, e.g. when that query's top values
 * arrive after the new query's. A provider publishes what the chart shows and links to (its
 * filter, value order and totals) from its newest query only. Otherwise a chart whose field a
 * viewer picked could link to Explore with a filter on the field it started on.
 */
export class NewestQuery {
  private count = 0;

  /** Registers a new query; the returned check tells whether it is still the newest. */
  next(): () => boolean {
    const id = ++this.count;
    return () => id === this.count;
  }
}
