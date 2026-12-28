import { get, writable } from 'svelte/store';

export interface LightboxItem {
	src: string;
	/** The address exactly as the entry has it, to look its details up by. */
	ref?: string;
	/** Low-resolution version shown while the full image loads. */
	thumb?: string;
	alt?: string;
	title?: string;
	/** The clip of a live photo, played over the image. */
	live?: string;
	/** The photo's own live playback mode (loop, once, off), if set. */
	liveMode?: string;
	/** Set when `src` is a video, played with its own controls. */
	video?: boolean;
	/** A video's poster frame. */
	poster?: string;
}

export interface LightboxRequest {
	items: LightboxItem[];
	index: number;
	/** Show each image's media library details. */
	details?: boolean;
	/** Takes an image, by its `ref`, out of the entry; unset when it is read-only. */
	onRemove?: (ref: string) => void;
}

/** The lightbox mounted in the root layout renders whatever is set here. */
export const lightbox = writable<LightboxRequest | null>(null);

export function openLightbox(items: LightboxItem[], index = 0, options: Pick<LightboxRequest, 'details' | 'onRemove'> = {}) {
	if (items.length === 0) return;
	lightbox.set({ items, index: Math.min(Math.max(index, 0), items.length - 1), ...options });
}

export function closeLightbox() {
	lightbox.set(null);
}

/**
 * Takes an image out of the entry the lightbox shows and moves on to the next
 * one, closing after the last.
 */
export function removeFromEntry(ref: string) {
	const request = get(lightbox);
	if (!request?.onRemove) return;
	request.onRemove(ref);
	const items = request.items.filter((item) => item.ref !== ref);
	if (items.length === 0) closeLightbox();
	else lightbox.set({ ...request, items, index: Math.min(request.index, items.length - 1) });
}

function imageItem(img: HTMLImageElement): LightboxItem {
	// Entries may show a lighter variant; the lightbox always wants the
	// original, with what is on screen as its instant placeholder.
	const shown = img.currentSrc || img.src;
	const original = img.dataset.fullSrc ? new URL(img.dataset.fullSrc, window.location.href).toString() : shown;
	return {
		src: original,
		ref: img.dataset.fullSrc || img.getAttribute('src') || undefined,
		thumb: original !== shown ? shown : undefined,
		alt: img.alt || undefined,
		live: img.dataset.liveVideo || undefined,
		liveMode: img.dataset.liveMode || undefined
	};
}

/**
 * Opens the given image in the lightbox, with every other image of `scope`
 * reachable through prev/next.
 */
export function openLightboxFor(img: HTMLImageElement, scope: ParentNode | null) {
	const images = scope
		? Array.from(scope.querySelectorAll<HTMLImageElement>('img')).filter(
				(el) => el.src && !el.closest('[data-lightbox-ignore]') && el.dataset.uploading !== 'true'
			)
		: [img];
	const index = Math.max(images.indexOf(img), 0);
	openLightbox((images.length ? images : [img]).map(imageItem), index);
}

function videoItem(video: HTMLVideoElement): LightboxItem {
	return {
		src: video.src,
		ref: video.getAttribute('src') || undefined,
		title: video.title || undefined,
		alt: video.getAttribute('aria-label') || undefined,
		video: true,
		poster: video.poster || undefined
	};
}

/**
 * Opens an entry's image or video in the lightbox with its media library
 * details, the entry's other images and videos reachable through prev/next.
 */
export function openMediaDetails(target: HTMLImageElement | HTMLVideoElement, scope: ParentNode, onRemove?: (ref: string) => void) {
	// Clips of live photos are videos too, but belong to their image.
	const media = Array.from(scope.querySelectorAll<HTMLImageElement | HTMLVideoElement>('img, .image-wrapper.is-video > video')).filter(
		(el) => el === target || (!!el.src && !el.closest('[data-lightbox-ignore]') && el.dataset.uploading !== 'true')
	);
	openLightbox(
		media.map((el) => (el instanceof HTMLVideoElement ? videoItem(el) : imageItem(el))),
		media.indexOf(target),
		{ details: true, onRemove }
	);
}

/**
 * Svelte action for read-only content (book pages, history previews): clicking
 * any image inside the node opens it in the lightbox.
 */
export function lightboxImages(node: HTMLElement) {
	function handleClick(event: MouseEvent) {
		const target = event.target as HTMLElement | null;
		if (!(target instanceof HTMLImageElement) || target.closest('a[href]')) return;
		event.preventDefault();
		event.stopPropagation();
		openLightboxFor(target, node);
	}
	node.addEventListener('click', handleClick);
	node.classList.add('lightbox-scope');
	return {
		destroy() {
			node.removeEventListener('click', handleClick);
			node.classList.remove('lightbox-scope');
		}
	};
}
