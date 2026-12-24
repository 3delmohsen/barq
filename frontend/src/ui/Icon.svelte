<script lang="ts" module>
  // One hand-drawn set on a 16 px grid, 1.5 px strokes.
  const paths = {
    pause: 'M5.5 3.5v9M10.5 3.5v9',
    play: 'M5 3.2v9.6l7.5-4.8z',
    x: 'M4 4l8 8M12 4l-8 8',
    min: 'M3.5 8h9',
    max: 'M3.5 3.5h9v9h-9z',
    more: 'M8 3.6v.01M8 8v.01M8 12.4v.01',
    folder: 'M2 4.5v7.8h12V5.8H8L6.6 4.5z',
    link: 'M6.8 9.2l2.4-2.4M7.3 4.9l1.2-1.2a2.7 2.7 0 013.8 3.8l-1.2 1.2M8.7 11.1l-1.2 1.2a2.7 2.7 0 01-3.8-3.8l1.2-1.2',
    retry: 'M12.8 8a4.8 4.8 0 11-1.5-3.5M12.9 2.6v2.6h-2.6',
    check: 'M3.5 8.5l3 3 6-7',
    gear: 'M8 5.8a2.2 2.2 0 100 4.4 2.2 2.2 0 000-4.4zM8 1.8v1.7M8 12.5v1.7M1.8 8h1.7M12.5 8h1.7M3.6 3.6l1.2 1.2M11.2 11.2l1.2 1.2M12.4 3.6l-1.2 1.2M4.8 11.2l-1.2 1.2',
    plus: 'M8 3.2v9.6M3.2 8h9.6',
    clock: 'M8 2.4a5.6 5.6 0 100 11.2A5.6 5.6 0 008 2.4zM8 5v3.2l2 1.3',
    gauge: 'M2.6 11.4a6 6 0 1110.8 0M8 9.2l2.4-3',
    up: 'M8 12.5V3.8M4.4 7.2L8 3.6l3.6 3.6',
    bin: 'M3 4.6h10M6.4 4.4V2.9h3.2v1.5M4.3 4.8l.6 8.3h6.2l.6-8.3M6.8 7v3.8M9.2 7v3.8',
    mini: 'M2.2 3.4h11.6v9.2H2.2zM8.4 8.2h4v3h-4z',
    search: 'M7.2 2.8a4.4 4.4 0 100 8.8 4.4 4.4 0 000-8.8zM10.6 10.6l2.8 2.8',
    down: 'M4 6.2l4 4 4-4',
    globe: 'M8 2.2a5.8 5.8 0 100 11.6A5.8 5.8 0 008 2.2zM2.4 8h11.2M8 2.2c-3.4 3.4-3.4 8.2 0 11.6M8 2.2c3.4 3.4 3.4 8.2 0 11.6',
    back: 'M3.4 8h9.4M7.2 4.2L3.4 8l3.8 3.8',
    list: 'M3 4.4h10M3 8h10M3 11.6h6',
    key: 'M5.4 7.2a2.6 2.6 0 100 5.2 2.6 2.6 0 000-5.2zM7.3 8l5.5-5.2M10.4 5l1.8 1.9',
    phone: 'M4.8 1.9h6.4v12.2H4.8zM7.3 12h1.4',
    net: 'M8 2.4v3.2M5.9 2.4h4.2v3.2H5.9zM3.6 10.4V8h8.8v2.4M8 5.6v4.8M2.2 10.4H5v3.2H2.2zM6.6 10.4h2.8v3.2H6.6zM11 10.4h2.8v3.2H11z',
    peers: 'M8 2.2a1.7 1.7 0 100 3.4 1.7 1.7 0 000-3.4zM3.8 10.4a1.7 1.7 0 100 3.4 1.7 1.7 0 000-3.4zM12.2 10.4a1.7 1.7 0 100 3.4 1.7 1.7 0 000-3.4zM7.2 5.4l-2.6 5.1M8.8 5.4l2.6 5.1M5.6 12.1h4.8',
    copy: 'M5.6 5.6h7.2v7.2H5.6zM10.4 5.4V3.2H3.2v7.2h2.2',
  } as const;
  export type IconName = keyof typeof paths;
</script>

<script lang="ts">
  let { name, size = 16 }: { name: IconName; size?: number } = $props();
</script>

<svg width={size} height={size} viewBox="0 0 16 16" aria-hidden="true" class={{ fill: name === 'play', flip: name === 'back' }}>
  <path d={paths[name]} stroke-width={name === 'more' ? 2.4 : name === 'pause' ? 2 : 1.5} />
</svg>

<style>
  svg { display: block; flex: none; }
  path { fill: none; stroke: currentColor; stroke-linecap: round; stroke-linejoin: round; }
  .fill path { fill: currentColor; }
  :global([dir='rtl']) .flip { transform: scaleX(-1); }
</style>
