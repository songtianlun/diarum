<script lang="ts">
	import { slide } from 'svelte/transition';
	import { t } from '$lib/i18n';
	import { ALL_TIME, binsToRange, buildBins, lastDays, rangeToBins, type TimeRange } from './timeline';
	import { formatDayRange } from './photos';

	let {
		days,
		range,
		count,
		onchange
	}: {
		/** The day of every check-in, whether shown or not. */
		days: string[];
		range: TimeRange;
		/** How many check-ins the range leaves on the map. */
		count: number;
		/** `done` is false while a handle is still being dragged. */
		onchange: (range: TimeRange, done: boolean) => void;
	} = $props();

	let track: HTMLDivElement | undefined = $state();
	let showDates = $state(false);

	const bins = $derived(buildBins(days));
	const peak = $derived(Math.max(1, ...bins.map((bin) => bin.count)));
	const covered = $derived(bins.length ? rangeToBins(bins, range) : ([0, 0] as [number, number]));
	const first = $derived(bins.length ? days.reduce((a, b) => (b < a ? b : a)) : '');
	const last = $derived(bins.length ? days.reduce((a, b) => (b > a ? b : a)) : '');
	const isAll = $derived(!range.from && !range.to);
	const label = $derived.by(() => {
		if (!first) return '';
		if (isAll) return $t('photoMap.allTime');
		const from = range.from || (first < range.to ? first : range.to);
		const to = range.to || (last > range.from ? last : range.from);
		return formatDayRange(from, to);
	});

	const years = $derived([...new Set(bins.filter((bin) => bin.count).flatMap((bin) => [bin.from.slice(0, 4), bin.to.slice(0, 4)]))].sort().reverse());
	const presets = $derived([
		{ label: $t('photoMap.all'), range: ALL_TIME },
		{ label: $t('photoMap.last30'), range: lastDays(30) },
		{ label: $t('photoMap.last365'), range: lastDays(365) },
		...years.map((year) => ({ label: year, range: { from: `${year}-01-01`, to: `${year}-12-31` } }))
	]);

	// Dragging: a handle moves one end, the middle moves the whole window.
	let drag: { part: 'start' | 'end' | 'window'; pointer: number; origin: number; from: [number, number] } | null = $state(null);
	let frame = 0;
	let queued: TimeRange | null = null;

	function emit(next: TimeRange, done: boolean) {
		queued = next;
		cancelAnimationFrame(frame);
		if (done) {
			onchange(next, true);
			return;
		}
		// At most one map update per frame, however fast the pointer moves.
		frame = requestAnimationFrame(() => queued && onchange(queued, false));
	}

	function position(event: PointerEvent): number {
		const box = track!.getBoundingClientRect();
		return ((event.clientX - box.left) / box.width) * bins.length;
	}

	function startDrag(event: PointerEvent) {
		if (event.button !== 0 || drag || bins.length < 2) return;
		const at = position(event);
		const [start, end] = covered;
		// Fingers need room: the nearer handle wins within 26 px of either.
		const reach = (26 / track!.clientWidth) * bins.length;
		const toStart = Math.abs(at - start);
		const toEnd = Math.abs(at - (end + 1));
		let part: 'start' | 'end' | 'window';
		if (Math.min(toStart, toEnd) <= reach || at < start || at > end + 1 || isAll) part = toStart < toEnd ? 'start' : 'end';
		else part = 'window';
		drag = { part, pointer: event.pointerId, origin: at, from: [start, end] };
		track!.setPointerCapture(event.pointerId);
		moveDrag(event);
	}

	function moveDrag(event: PointerEvent, done = false) {
		if (!drag || event.pointerId !== drag.pointer) return;
		const at = position(event);
		let [start, end] = drag.from;
		if (drag.part === 'start') start = Math.min(end, Math.max(0, Math.round(at)));
		else if (drag.part === 'end') end = Math.max(start, Math.min(bins.length - 1, Math.round(at) - 1));
		else {
			const shift = Math.min(bins.length - 1 - end, Math.max(-start, Math.round(at - drag.origin)));
			// A tap on the window leaves exact dates alone.
			if (shift === 0 && start === covered[0] && end === covered[1]) return done ? onchange(range, true) : undefined;
			start += shift;
			end += shift;
		}
		if (!done && start === covered[0] && end === covered[1]) return;
		if (done && start === covered[0] && end === covered[1]) emit(range, true);
		else emit(binsToRange(bins, start, end), done);
	}

	function endDrag(event: PointerEvent) {
		if (!drag || event.pointerId !== drag.pointer) return;
		if (event.type === 'pointerup') moveDrag(event, true);
		drag = null;
	}

	function onKey(event: KeyboardEvent, part: 'start' | 'end') {
		const step = { ArrowLeft: -1, ArrowDown: -1, ArrowRight: 1, ArrowUp: 1, PageDown: -6, PageUp: 6, Home: -Infinity, End: Infinity }[event.key];
		if (step === undefined) return;
		event.preventDefault();
		let [start, end] = covered;
		if (part === 'start') start = Math.min(end, Math.max(0, start + step));
		else end = Math.max(start, Math.min(bins.length - 1, end + step));
		onchange(binsToRange(bins, start, end), true);
	}

	function setDate(side: 'from' | 'to', value: string) {
		const next = { ...range, [side]: value };
		// Picking a start after the end (or the reverse) means that one day.
		if (next.from && next.to && next.from > next.to) next[side === 'from' ? 'to' : 'from'] = value;
		onchange(next, true);
	}

	function same(a: TimeRange, b: TimeRange) {
		return a.from === b.from && a.to === b.to;
	}
</script>

<section class="filter" aria-label={$t('photoMap.timeFilter')}>
	<div class="flex items-center gap-2 px-4 pt-2.5">
		<button type="button" class="label" aria-expanded={showDates} title={$t('photoMap.pickDates')} onclick={() => (showDates = !showDates)}>
			<svg class="w-4 h-4 shrink-0 text-muted-foreground" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M8 7V3m8 4V3m-9 8h10M5 21h14a2 2 0 002-2V7a2 2 0 00-2-2H5a2 2 0 00-2 2v12a2 2 0 002 2z" /></svg>
			<span class="truncate">{label}</span>
			<svg class="w-3.5 h-3.5 shrink-0 text-muted-foreground transition-transform duration-200 {showDates ? 'rotate-180' : ''}" fill="none" stroke="currentColor" viewBox="0 0 24 24" aria-hidden="true"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M6 9l6 6 6-6" /></svg>
		</button>
		<span class="ml-auto shrink-0 text-xs text-muted-foreground tabular-nums" aria-live="polite">{$t(count === 1 ? 'photoMap.spotCountOne' : 'photoMap.spotCount', { count })}</span>
	</div>

	{#if showDates}
		<div class="flex items-center gap-2 px-4 pt-2" transition:slide={{ duration: 160 }}>
			<input type="date" class="date" aria-label={$t('photoMap.from')} value={range.from || first} max={last} onchange={(event) => setDate('from', event.currentTarget.value)} />
			<span class="text-muted-foreground" aria-hidden="true">–</span>
			<input type="date" class="date" aria-label={$t('photoMap.to')} value={range.to || last} min={first} onchange={(event) => setDate('to', event.currentTarget.value)} />
		</div>
	{/if}

	{#if bins.length > 1}
		<div class="px-6 pt-2">
			<div
				bind:this={track}
				class="track"
				class:dragging={!!drag}
				role="presentation"
				onpointerdown={startDrag}
				onpointermove={(event) => moveDrag(event)}
				onpointerup={endDrag}
				onpointercancel={endDrag}
			>
				<div class="bars" style="gap: {bins.length > 60 ? 1 : 2}px" aria-hidden="true">
					{#each bins as bin, i (bin.from)}
						<span class="bar" class:on={i >= covered[0] && i <= covered[1]} style="height: {bin.count ? 14 + 86 * Math.sqrt(bin.count / peak) : 5}%"></span>
					{/each}
				</div>
				<div class="window" style="left: {(covered[0] / bins.length) * 100}%; right: {100 - ((covered[1] + 1) / bins.length) * 100}%"></div>
				{#each ['start', 'end'] as const as part}
					{@const at = part === 'start' ? covered[0] : covered[1] + 1}
					<button
						type="button"
						class="handle"
						style="left: {(at / bins.length) * 100}%"
						role="slider"
						aria-label={$t(part === 'start' ? 'photoMap.from' : 'photoMap.to')}
						aria-valuemin={0}
						aria-valuemax={bins.length - 1}
						aria-valuenow={part === 'start' ? covered[0] : covered[1]}
						aria-valuetext={part === 'start' ? bins[covered[0]].from : bins[covered[1]].to}
						onkeydown={(event) => onKey(event, part)}
					><span></span></button>
				{/each}
			</div>
		</div>
	{/if}

	<div class="presets">
		{#each presets as preset (preset.label)}
			<button type="button" class="chip" class:active={same(preset.range, range)} aria-pressed={same(preset.range, range)} onclick={() => onchange(preset.range, true)}>{preset.label}</button>
		{/each}
	</div>
</section>

<style>
	.filter {
		border: 1px solid hsl(var(--border) / 0.7);
		border-radius: 20px;
		background: hsl(var(--card) / 0.92);
		backdrop-filter: blur(16px);
		-webkit-backdrop-filter: blur(16px);
		box-shadow: 0 8px 30px rgb(0 0 0 / 0.14);
		user-select: none;
		-webkit-user-select: none;
	}

	.label {
		display: flex;
		align-items: center;
		gap: 6px;
		min-width: 0;
		min-height: 32px;
		margin-left: -6px;
		padding: 0 6px;
		border-radius: 8px;
		color: hsl(var(--foreground));
		font-size: 14px;
		font-weight: 600;
	}

	.date {
		flex: 1;
		min-width: 0;
		height: 38px;
		padding: 0 10px;
		border: 1px solid hsl(var(--border));
		border-radius: 10px;
		background: hsl(var(--background));
		color: hsl(var(--foreground));
		/* 16px keeps iOS from zooming the page on focus. */
		font-size: 16px;
	}

	:global(.dark) .date {
		color-scheme: dark;
	}

	.track {
		position: relative;
		height: 44px;
		cursor: pointer;
		touch-action: none;
	}

	.bars {
		position: absolute;
		inset: 4px 0;
		display: flex;
		align-items: flex-end;
	}

	.bar {
		flex: 1;
		min-width: 0;
		border-radius: 2px 2px 0 0;
		background: hsl(var(--muted-foreground) / 0.25);
	}

	.bar.on {
		background: hsl(30 50% 52%);
	}

	.window {
		position: absolute;
		inset-block: 0;
		border-radius: 8px;
		background: hsl(30 50% 52% / 0.1);
		border: 1px solid hsl(30 50% 52% / 0.35);
		pointer-events: none;
	}

	.handle {
		position: absolute;
		top: 0;
		bottom: 0;
		width: 32px;
		margin-left: -16px;
		display: flex;
		align-items: center;
		justify-content: center;
		cursor: ew-resize;
		outline: none;
		touch-action: none;
	}

	.handle span {
		width: 12px;
		height: 28px;
		border: 2px solid hsl(30 50% 48%);
		border-radius: 999px;
		background: #fff;
		box-shadow: 0 1px 4px rgb(0 0 0 / 0.25);
		transition: transform 0.15s ease;
	}

	.dragging .handle span {
		transform: scale(1.12);
	}

	.handle:focus-visible span {
		box-shadow: 0 0 0 3px hsl(var(--ring) / 0.45);
	}

	.presets {
		display: flex;
		gap: 6px;
		padding: 8px 14px 12px;
		overflow-x: auto;
		overscroll-behavior-x: contain;
		scrollbar-width: none;
	}

	.presets::-webkit-scrollbar {
		display: none;
	}

	.chip {
		flex-shrink: 0;
		height: 32px;
		padding: 0 13px;
		border-radius: 999px;
		background: hsl(var(--muted));
		color: hsl(var(--foreground));
		font-size: 13px;
		white-space: nowrap;
	}

	.chip.active {
		background: hsl(var(--primary));
		color: hsl(var(--primary-foreground));
	}
</style>
