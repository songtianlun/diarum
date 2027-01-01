import { Extension } from '@tiptap/core';
import type { Node, Schema } from '@tiptap/pm/model';
import { Plugin, PluginKey } from '@tiptap/pm/state';
import { Decoration, DecorationSet } from '@tiptap/pm/view';
import type { Checkin } from '$lib/api/checkins';
import { formatCoordinates } from '$lib/components/map/photos';
import { drawSnapshot, type Place } from '$lib/components/map/snapshot';

/**
 * Shows the map of check-ins written down in an entry. An entry holds only a
 * link (see renderCheckinHTML on the server); the map is drawn around it and
 * never becomes part of the text, so entries stay small and portable.
 */

export const CHECKIN_LINK = 'a[href^="/map?checkin="]';

/** Where a check-in's link says it was. */
export function placeOfLink(href: string): Place | null {
	if (!href.startsWith('/map?checkin=')) return null;
	const at = new URLSearchParams(href.slice('/map?'.length)).get('at')?.split(',') ?? [];
	if (at.length !== 2 || at.some((part) => !part.trim())) return null;
	const [lat, lng] = at.map(Number);
	return Math.abs(lat) <= 90 && Math.abs(lng) <= 180 ? { lat, lng } : null;
}

/** The IDs of the check-ins an entry (HTML) links to. */
export function checkinsInEntry(html: string): Set<string> {
	return new Set(Array.from(html.matchAll(/href="\/map\?checkin=([^"&]+)/g), ([, id]) => id));
}

/** Writes a check-in down for an entry, just like renderCheckinHTML on the server. */
export function checkinNode(schema: Schema, { id, lat, lng, name, address }: Checkin): Node {
	const coordinates = formatCoordinates(lat, lng);
	const label = name || coordinates;
	const href = `/map?checkin=${encodeURIComponent(id)}&at=${lat},${lng}`;
	const lines = [schema.text(`📍 ${label}`, [schema.marks.link.create({ href })])];
	if (address) lines.push(schema.text(address));
	if (label !== coordinates) lines.push(schema.text(coordinates));
	return schema.nodes.paragraph.create(
		null,
		lines.flatMap((line, index) => (index ? [schema.nodes.hardBreak.create(), line] : [line]))
	);
}

const stops = new WeakMap<globalThis.Node, () => void>();

function createMap(href: string, place: Place): HTMLElement {
	const link = document.createElement('a');
	link.className = 'checkin-map';
	link.href = href;
	link.draggable = false;
	link.contentEditable = 'false';
	// The link in the text right below says the same.
	link.tabIndex = -1;
	link.setAttribute('aria-hidden', 'true');
	stops.set(link, drawSnapshot(link, place));
	return link;
}

function removeMap(node: globalThis.Node) {
	stops.get(node)?.();
	stops.delete(node);
}

function decorate(doc: Node): DecorationSet {
	const decorations: Decoration[] = [];
	doc.descendants((node, pos) => {
		if (!node.isTextblock) return true;
		let found: { href: string; place: Place } | undefined;
		node.forEach((child) => {
			const href = child.marks.find((mark) => mark.type.name === 'link')?.attrs.href;
			const place = !found && typeof href === 'string' ? placeOfLink(href) : null;
			if (place) found = { href, place };
		});
		if (!found) return false;
		const { href, place } = found;
		decorations.push(
			Decoration.widget(pos, () => createMap(href, place), {
				key: href,
				side: -1,
				ignoreSelection: true,
				destroy: removeMap
			}),
			Decoration.node(pos, pos + node.nodeSize, { class: 'checkin-text' })
		);
		return false;
	});
	return DecorationSet.create(doc, decorations);
}

/** For the editor. */
export const CheckinMaps = Extension.create({
	name: 'checkinMaps',

	addProseMirrorPlugins() {
		const key = new PluginKey<DecorationSet>('checkinMaps');
		return [
			new Plugin<DecorationSet>({
				key,
				state: {
					init: (_config, state) => decorate(state.doc),
					apply: (tr, current) => (tr.docChanged ? decorate(tr.doc) : current)
				},
				props: {
					decorations: (state) => key.getState(state)
				}
			})
		];
	}
});

/** For an entry shown as plain HTML: a Svelte action on what holds it. */
export function checkinMaps(node: HTMLElement) {
	let maps: HTMLElement[] = [];

	function clear() {
		maps.forEach(removeMap);
		maps = [];
	}

	function draw() {
		clear();
		node.querySelectorAll('.checkin-map').forEach((map) => map.remove());
		const blocks = new Set<Element>();
		for (const link of node.querySelectorAll(CHECKIN_LINK)) {
			const href = link.getAttribute('href') ?? '';
			const place = placeOfLink(href);
			const block = link.closest('p, h1, h2, h3, h4, h5, h6');
			if (!place || !block || blocks.has(block)) continue;
			blocks.add(block);
			block.classList.add('checkin-text');
			const map = createMap(href, place);
			block.before(map);
			maps.push(map);
		}
	}

	draw();
	// {@html} replaces everything when the entry changes.
	const observer = new MutationObserver((records) => {
		const ours = (child: globalThis.Node) => child instanceof Element && child.classList.contains('checkin-map');
		if (records.some((record) => [...record.addedNodes].some((child) => !ours(child)))) draw();
	});
	observer.observe(node, { childList: true });

	return {
		destroy() {
			observer.disconnect();
			clear();
		}
	};
}
