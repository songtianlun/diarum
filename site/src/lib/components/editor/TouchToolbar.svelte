<script lang="ts">
	import { onMount, tick, untrack } from 'svelte';
	import type { Editor } from '@tiptap/core';
	import { t } from '$lib/i18n';
	import { portal } from '$lib/utils/portal';

	/**
	 * The editor's tools on phones and tablets: a bar right above the keyboard
	 * while writing, and a single photo button otherwise.
	 *
	 * Nothing here may take the focus from the editor: that would close the
	 * keyboard and move the page under the finger. Hence the prevented
	 * mousedown, and commands that never call focus().
	 */
	let {
		editor,
		revision,
		focused,
		restBottom = '1.25rem',
		onimage,
		oncheckin,
		ongallery,
		onimageurl
	}: {
		editor: Editor;
		/** Changes with every transaction; the editor object itself does not. */
		revision: number;
		focused: boolean;
		/** Distance of the photo button from the bottom of the page. */
		restBottom?: string;
		onimage: () => void;
		oncheckin: () => void;
		ongallery: () => void;
		onimageurl: () => void;
	} = $props();

	let bar: HTMLDivElement | undefined = $state();
	let panel = $state<'insert' | 'format' | null>(null);
	/** Where the visible part of the page ends, measured from the top of fixed elements. */
	let edge = $state(0);
	/** Height of the keyboard. Unlike the edge, it stays put while the page is dragged. */
	let keyboard = $state(0);
	/** The visible part is being dragged across the page. */
	let panning = $state(false);

	const active = $derived.by(() => {
		void revision;
		const is = (name: string, attrs?: Record<string, unknown>) => editor.isActive(name, attrs);
		const list = is('bulletList') || is('orderedList') || is('taskList');
		return {
			h1: is('heading', { level: 1 }),
			h2: is('heading', { level: 2 }),
			h3: is('heading', { level: 3 }),
			text: is('paragraph') && !list && !is('blockquote'),
			bold: is('bold'),
			italic: is('italic'),
			underline: is('underline'),
			strike: is('strike'),
			highlight: is('highlight'),
			bulletList: is('bulletList'),
			orderedList: is('orderedList'),
			taskList: is('taskList'),
			quote: is('blockquote'),
			undo: editor.can().undo(),
			redo: editor.can().redo()
		};
	});

	const run = (command: (chain: ReturnType<Editor['chain']>) => ReturnType<Editor['chain']>) => {
		command(editor.chain()).run();
		// A heading is taller than the text it replaces.
		void tick().then(keepCaretVisible);
	};

	const styles = $derived([
		{ label: $t('editor.text'), on: active.text, size: 14, run: () => run((c) => c.clearNodes()) },
		...([1, 2, 3] as const).map((level) => ({
			label: $t('editor.heading', { level }),
			on: active[`h${level}`],
			size: 19 - level * 1.5,
			run: () => run((c) => c.toggleHeading({ level }))
		}))
	]);
	const marks = $derived([
		{ label: $t('editor.bold'), glyph: 'B', css: 'font-weight:800', on: active.bold, run: () => run((c) => c.toggleBold()) },
		{ label: $t('editor.italic'), glyph: 'I', css: 'font-style:italic;font-family:Georgia,serif', on: active.italic, run: () => run((c) => c.toggleItalic()) },
		{ label: $t('editor.underline'), glyph: 'U', css: 'text-decoration:underline;text-underline-offset:3px', on: active.underline, run: () => run((c) => c.toggleUnderline()) },
		{ label: $t('editor.strike'), glyph: 'S', css: 'text-decoration:line-through', on: active.strike, run: () => run((c) => c.toggleStrike()) },
		{ label: $t('editor.highlight'), glyph: 'A', css: 'background:hsl(48 96% 70%);color:#3b2a1a;border-radius:4px;padding:0 7px', on: active.highlight, run: () => run((c) => c.toggleHighlight()) }
	]);
	const blocks = $derived([
		{ label: $t('editor.bulletList'), icon: icons.bullets, on: active.bulletList, run: () => run((c) => c.toggleBulletList()) },
		{ label: $t('editor.orderedList'), icon: icons.numbers, on: active.orderedList, run: () => run((c) => c.toggleOrderedList()) },
		{ label: $t('editor.taskList'), icon: icons.todo, on: active.taskList, run: () => run((c) => c.toggleTaskList()) },
		{ label: $t('editor.quote'), icon: icons.quote, on: active.quote, run: () => run((c) => c.toggleBlockquote()) }
	]);
	const inserts = $derived([
		{ label: $t('checkin.action'), icon: icons.pin, run: oncheckin },
		{ label: $t('editor.gallery'), icon: icons.gallery, run: ongallery },
		{ label: $t('editor.imageUrl'), icon: icons.link, run: onimageurl },
		{ label: $t('editor.codeBlock'), icon: icons.code, run: () => run((c) => c.toggleCodeBlock()) },
		{ label: $t('editor.divider'), icon: icons.divider, run: () => run((c) => c.setHorizontalRule()) }
	]);

	function toggle(next: 'insert' | 'format') {
		panel = panel === next ? null : next;
		void tick().then(keepCaretVisible);
	}

	/** Scrolls the line being written out from under the bar. Returns whether it had to. */
	function keepCaretVisible(): boolean {
		if (!bar || !focused || editor.isDestroyed) return false;
		const { bottom } = editor.view.coordsAtPos(editor.state.selection.head);
		const hidden = bottom + 14 - bar.getBoundingClientRect().top;
		if (hidden <= 0) return false;
		// Some views scroll inside the page instead of scrolling the page.
		let scroller: HTMLElement | null = editor.view.dom.parentElement;
		while (scroller && !(scroller.scrollHeight > scroller.clientHeight + 1 && /auto|scroll/.test(getComputedStyle(scroller).overflowY))) scroller = scroller.parentElement;
		(scroller && scroller !== document.body ? scroller : window).scrollBy({ top: hidden });
		return true;
	}

	$effect(() => {
		if (!focused) panel = null;
		// Other floating buttons make room.
		document.body.classList.toggle('touch-editing', focused);
		return () => document.body.classList.remove('touch-editing');
	});

	// Leaves room to scroll the last lines above the keyboard and the bar.
	$effect(() => {
		document.body.style.setProperty('--keyboard', `${keyboard}px`);
		return () => document.body.style.removeProperty('--keyboard');
	});

	// Keyboards cover the page without resizing it. Read the visible part on
	// every frame: iOS changes it in several steps while the keyboard opens.
	$effect(() => {
		if (!focused) return;
		const viewport = window.visualViewport;
		let frame = 0;
		let offset = viewport?.offsetTop ?? 0;
		let dragged = false;
		let movedAt = 0;
		let resizedAt = 0;
		let settled = true;

		const follow = (now: number) => {
			frame = requestAnimationFrame(follow);
			const page = document.documentElement.clientHeight;
			const top = viewport?.offsetTop ?? 0;
			const height = viewport?.height ?? page;
			const covered = Math.round(page - height * (viewport?.scale ?? 1));
			// Browser bars that slide away are not a keyboard.
			const next = covered > 80 ? covered : 0;

			edge = top + height;
			if (next !== keyboard) {
				keyboard = next;
				resizedAt = now;
				settled = false;
			}
			if (top !== offset) {
				offset = top;
				movedAt = now;
			}
			// The bar can only trail the finger, so it steps aside meanwhile.
			panning = dragged && movedAt > 0 && now - movedAt < 150;
			if (!settled && now - resizedAt > 150) {
				settled = true;
				if (!dragged) settle();
			}
		};
		const settle = () => {
			if (keepCaretVisible() || !keyboard || window.scrollY <= 0) return;
			// iOS may report an outdated position until the page scrolls.
			window.scrollBy({ top: -1, behavior: 'instant' });
			requestAnimationFrame(() => window.scrollBy({ top: 1, behavior: 'instant' }));
		};
		const touched = () => {
			dragged = false;
			movedAt = 0;
		};
		const drag = () => (dragged = true);

		untrack(() => follow(performance.now()));
		window.addEventListener('touchstart', touched, { passive: true });
		window.addEventListener('touchmove', drag, { passive: true });
		return () => {
			cancelAnimationFrame(frame);
			window.removeEventListener('touchstart', touched);
			window.removeEventListener('touchmove', drag);
			keyboard = 0;
			panning = false;
		};
	});

	onMount(() => {
		const typing = () => (panel = null);
		const dom = editor.view.dom;
		dom.addEventListener('beforeinput', typing);
		return () => dom.removeEventListener('beforeinput', typing);
	});
</script>

<script lang="ts" module>
	const icons = {
		image: '<rect x="3" y="4" width="18" height="16" rx="3"/><circle cx="8.5" cy="9.5" r="1.6"/><path d="M4 18l5.2-5a2 2 0 012.7 0L18 19M14 15l1.6-1.5a2 2 0 012.7 0L21 16"/>',
		pin: '<path d="M12 21s-7-6.1-7-11a7 7 0 1114 0c0 4.9-7 11-7 11z"/><circle cx="12" cy="10" r="2.5"/>',
		plus: '<path d="M12 5v14M5 12h14"/>',
		undo: '<path d="M8 5L4 9l4 4M4 9h10a5.5 5.5 0 010 11h-3"/>',
		redo: '<path d="M16 5l4 4-4 4M20 9H10a5.5 5.5 0 000 11h3"/>',
		keyboard: '<rect x="3" y="4" width="18" height="11" rx="2.5"/><path d="M7 8h.01M10.3 8h.01M13.6 8h.01M17 8h.01M8.5 11.5h7M9.5 18.5L12 21l2.5-2.5"/>',
		bullets: '<path d="M9 6h11M9 12h11M9 18h11M4.5 6h.01M4.5 12h.01M4.5 18h.01"/>',
		numbers: '<path d="M10 6h10M10 12h10M10 18h10M4 5l1.5-1v5M4 14.5c.3-1.6 2.8-1.4 2.6.2C6.5 16 4 17 4 18.5h2.7"/>',
		todo: '<rect x="4" y="4" width="16" height="16" rx="4"/><path d="M8.5 12.2l2.5 2.5 4.8-5.2"/>',
		quote: '<path d="M5 17c3 0 5-1.8 5-6V7H4.5v5H8M14 17c3 0 5-1.8 5-6V7h-5.5v5H17"/>',
		gallery: '<path d="M17 21H6a3 3 0 01-3-3V8"/><rect x="7" y="3" width="14" height="14" rx="2.5"/><circle cx="11.5" cy="7.5" r="1.3"/><path d="M8 15l3.5-3.3a1.5 1.5 0 012 0L18 16"/>',
		link: '<path d="M10 13.5a4.5 4.5 0 006.7.5l3-3a4.5 4.5 0 00-6.4-6.4l-1.3 1.3M14 10.5a4.5 4.5 0 00-6.7-.5l-3 3a4.5 4.5 0 006.4 6.4l1.3-1.3"/>',
		code: '<path d="M16 17l5-5-5-5M8 7l-5 5 5 5"/>',
		divider: '<path d="M3 12h18"/><path d="M7 6.5h10M7 17.5h10" opacity=".35"/>'
	};
</script>

{#snippet icon(path: string)}
	<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">{@html path}</svg>
{/snippet}

<div class="touch-tools" use:portal>
	{#if focused}
		<!-- svelte-ignore a11y_interactive_supports_focus -->
		<div bind:this={bar} class="dock" class:resting={keyboard === 0} class:panning style="--edge: {edge}px" role="toolbar" aria-label={$t('editor.toolbar')} onmousedown={(event) => event.preventDefault()}>
			{#if panel === 'format'}
				<div class="panel">
					<div class="segment">
						{#each styles as style (style.label)}
							<button type="button" aria-pressed={style.on} style="font-size: {style.size}px" onclick={style.run}>{style.label}</button>
						{/each}
					</div>
					<div class="segment">
						{#each marks as mark (mark.glyph)}
							<button type="button" aria-label={mark.label} aria-pressed={mark.on} onclick={mark.run}><span style={mark.css}>{mark.glyph}</span></button>
						{/each}
					</div>
					<div class="segment labelled">
						{#each blocks as block (block.label)}
							<button type="button" aria-pressed={block.on} onclick={block.run}>{@render icon(block.icon)}<small>{block.label}</small></button>
						{/each}
					</div>
				</div>
			{:else if panel === 'insert'}
				<div class="panel tiles">
					{#each inserts as item (item.label)}
						<button
							type="button"
							onclick={() => {
								panel = null;
								item.run();
							}}><span class="tile">{@render icon(item.icon)}</span>{item.label}</button
						>
					{/each}
				</div>
			{/if}
			<div class="bar">
				<button type="button" class="photo" aria-label={$t('editor.addImage')} onclick={onimage}>{@render icon(icons.image)}<span>{$t('editor.image')}</span></button>
				<button type="button" class="plus" class:open={panel === 'insert'} aria-label={$t('editor.insert')} aria-expanded={panel === 'insert'} onclick={() => toggle('insert')}>{@render icon(icons.plus)}</button>
				<button type="button" class="style" aria-label={$t('editor.format')} aria-expanded={panel === 'format'} onclick={() => toggle('format')}>Aa</button>
				<button type="button" aria-label={$t('editor.taskList')} aria-pressed={active.taskList} onclick={() => run((c) => c.toggleTaskList())}>{@render icon(icons.todo)}</button>
				<button type="button" aria-label={$t('editor.undo')} disabled={!active.undo} onclick={() => run((c) => c.undo())}>{@render icon(icons.undo)}</button>
				<button type="button" aria-label={$t('editor.redo')} disabled={!active.redo} onclick={() => run((c) => c.redo())}>{@render icon(icons.redo)}</button>
				<button type="button" class="done" aria-label={$t('editor.hideKeyboard')} onclick={() => editor.view.dom.blur()}>{@render icon(icons.keyboard)}</button>
			</div>
		</div>
	{:else}
		<button type="button" class="rest" style="--rest: {restBottom}" aria-label={$t('editor.addImage')} onclick={onimage}>{@render icon(icons.image)}{$t('editor.image')}</button>
	{/if}
</div>

<style>
	button {
		touch-action: manipulation;
		-webkit-tap-highlight-color: transparent;
		-webkit-user-select: none;
		user-select: none;
	}

	svg {
		flex-shrink: 0;
		width: 22px;
		height: 22px;
	}

	.dock {
		position: fixed;
		top: 0;
		right: 0;
		left: 0;
		z-index: 40;
		border-top: 1px solid hsl(var(--border));
		background: hsl(var(--card));
		box-shadow: 0 -6px 24px rgb(0 0 0 / 0.08);
		transform: translateY(calc(var(--edge) - 100%));
		transition: opacity 0.12s;
	}

	/* Shows behind the rounded corners of the keyboard. */
	.dock::after {
		position: absolute;
		top: 100%;
		right: 0;
		left: 0;
		height: 48px;
		background: inherit;
		content: '';
	}

	.dock.panning {
		opacity: 0;
		pointer-events: none;
	}

	.dock.resting {
		padding-bottom: env(safe-area-inset-bottom);
	}

	.bar {
		display: flex;
		align-items: center;
		gap: 2px;
		max-width: 640px;
		margin: 0 auto;
		padding: 5px 6px;
	}

	.bar button {
		display: flex;
		flex: 1 1 0;
		align-items: center;
		justify-content: center;
		min-width: 0;
		height: 44px;
		border-radius: 12px;
		color: hsl(var(--foreground));
	}

	.bar button:active,
	.panel button:active {
		background: hsl(var(--muted));
	}

	.bar button:disabled {
		opacity: 0.3;
	}

	.bar button[aria-pressed='true'],
	.bar button[aria-expanded='true'] {
		background: hsl(var(--muted));
		color: hsl(var(--primary));
	}

	.bar .photo {
		flex: 0 0 auto;
		gap: 6px;
		margin-right: 4px;
		padding: 0 14px 0 11px;
		background: hsl(var(--primary));
		color: hsl(var(--primary-foreground));
		font-size: 14px;
		font-weight: 600;
	}

	.bar .photo:active {
		background: hsl(var(--primary) / 0.85);
	}

	.style {
		font-size: 18px;
		font-weight: 600;
	}

	.plus :global(svg) {
		transition: transform 0.18s ease;
	}

	.plus.open :global(svg) {
		transform: rotate(45deg);
	}

	.bar .done {
		color: hsl(var(--muted-foreground));
	}

	.panel {
		display: flex;
		flex-direction: column;
		gap: 8px;
		max-width: 640px;
		margin: 0 auto;
		padding: 10px 10px 4px;
		animation: panel-in 0.16s ease-out;
	}

	.segment {
		display: flex;
		gap: 3px;
		padding: 3px;
		border-radius: 13px;
		background: hsl(var(--muted) / 0.7);
	}

	.segment button {
		display: flex;
		flex: 1 1 0;
		align-items: center;
		justify-content: center;
		gap: 6px;
		min-width: 0;
		height: 42px;
		border-radius: 10px;
		color: hsl(var(--foreground));
		font-size: 17px;
		font-weight: 600;
		white-space: nowrap;
	}

	.segment button[aria-pressed='true'] {
		background: hsl(var(--card));
		color: hsl(var(--primary));
		box-shadow:
			0 0 0 1.5px hsl(var(--primary) / 0.55),
			0 1px 4px rgb(0 0 0 / 0.1);
	}

	.labelled svg {
		width: 19px;
		height: 19px;
	}

	.labelled small {
		font-size: 13px;
	}

	.tiles {
		flex-direction: row;
	}

	.tiles button {
		display: flex;
		flex: 1 1 0;
		flex-direction: column;
		align-items: center;
		gap: 6px;
		padding: 6px 0;
		border-radius: 14px;
		color: hsl(var(--foreground));
		font-size: 12px;
	}

	.tile {
		display: flex;
		align-items: center;
		justify-content: center;
		width: 52px;
		height: 52px;
		border-radius: 16px;
		background: hsl(var(--muted));
		color: hsl(var(--primary));
	}

	.rest {
		position: fixed;
		bottom: max(var(--rest), env(safe-area-inset-bottom));
		left: 1.25rem;
		z-index: 30;
		display: inline-flex;
		align-items: center;
		gap: 7px;
		height: 48px;
		padding: 0 18px 0 14px;
		border: 1px solid hsl(var(--border));
		border-radius: 999px;
		background: hsl(var(--card));
		color: hsl(var(--foreground));
		font-size: 14px;
		font-weight: 600;
		box-shadow: 0 6px 20px rgb(0 0 0 / 0.14);
	}

	.rest:active {
		transform: scale(0.97);
	}

	:global(body.touch-editing .quick-write-fab) {
		display: none;
	}

	:global(body.touch-editing .tiptap-editor-content) {
		padding-bottom: calc(var(--keyboard, 0px) + 80px);
	}

	@media (max-width: 350px) {
		.bar .photo span {
			display: none;
		}
	}

	@keyframes panel-in {
		from {
			opacity: 0;
			transform: translateY(8px);
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.panel {
			animation: none;
		}
	}
</style>
