import type { Editor, Range } from '@tiptap/core';

export interface CommandItem {
	title: string;
	description: string;
	icon: string;
	group: string;
	/** Other words that find it. */
	keywords?: string;
	command: (props: { editor: Editor; range: Range }) => void;
}

export type ImageUploadTrigger = () => void;
export type GalleryPickerTrigger = () => void;
export type ImageUrlTrigger = () => void;
export type CheckinTrigger = () => void;

let imageUploadTrigger: ImageUploadTrigger | null = null;
let galleryPickerTrigger: GalleryPickerTrigger | null = null;
let imageUrlTrigger: ImageUrlTrigger | null = null;
let checkinTrigger: CheckinTrigger | null = null;

export function setImageUploadTrigger(trigger: ImageUploadTrigger | null) {
	imageUploadTrigger = trigger;
}

export function setGalleryPickerTrigger(trigger: GalleryPickerTrigger | null) {
	galleryPickerTrigger = trigger;
}

export function setImageUrlTrigger(trigger: ImageUrlTrigger | null) {
	imageUrlTrigger = trigger;
}

export function setCheckinTrigger(trigger: CheckinTrigger | null) {
	checkinTrigger = trigger;
}

export const getSuggestionItems = (query: string): CommandItem[] => {
	const items: CommandItem[] = [
		{
			title: 'Text',
			description: 'Plain text',
			icon: 'text',
			group: 'FORMAT',
			command: ({ editor, range }) => {
				editor.chain().focus().deleteRange(range).setParagraph().run();
			},
		},
		{
			title: 'Heading 1',
			description: 'Large heading',
			icon: 'h1',
			group: 'FORMAT',
			command: ({ editor, range }) => {
				editor.chain().focus().deleteRange(range).setHeading({ level: 1 }).run();
			},
		},
		{
			title: 'Heading 2',
			description: 'Medium heading',
			icon: 'h2',
			group: 'FORMAT',
			command: ({ editor, range }) => {
				editor.chain().focus().deleteRange(range).setHeading({ level: 2 }).run();
			},
		},
		{
			title: 'Heading 3',
			description: 'Small heading',
			icon: 'h3',
			group: 'FORMAT',
			command: ({ editor, range }) => {
				editor.chain().focus().deleteRange(range).setHeading({ level: 3 }).run();
			},
		},
		{
			title: 'Bullet List',
			description: 'Unordered list',
			icon: 'list',
			group: 'LIST',
			command: ({ editor, range }) => {
				editor.chain().focus().deleteRange(range).toggleBulletList().run();
			},
		},
		{
			title: 'Numbered List',
			description: 'Ordered list',
			icon: 'list-ordered',
			group: 'LIST',
			command: ({ editor, range }) => {
				editor.chain().focus().deleteRange(range).toggleOrderedList().run();
			},
		},
		{
			title: 'Task List',
			description: 'Checklist',
			icon: 'check-square',
			group: 'LIST',
			command: ({ editor, range }) => {
				editor.chain().focus().deleteRange(range).toggleTaskList().run();
			},
		},
		{
			title: 'Image',
			description: 'Upload images or videos',
			icon: 'image',
			group: 'INSERT',
			command: ({ editor, range }) => {
				editor.chain().focus().deleteRange(range).run();
				if (imageUploadTrigger) {
					imageUploadTrigger();
				}
			},
		},
		{
			title: 'Image URL',
			description: 'Insert image from a link',
			icon: 'link',
			group: 'INSERT',
			command: ({ editor, range }) => {
				editor.chain().focus().deleteRange(range).run();
				if (imageUrlTrigger) {
					imageUrlTrigger();
				}
			},
		},
		{
			title: 'Gallery',
			description: 'Insert from gallery',
			icon: 'images',
			group: 'INSERT',
			command: ({ editor, range }) => {
				editor.chain().focus().deleteRange(range).run();
				if (galleryPickerTrigger) {
					galleryPickerTrigger();
				}
			},
		},
		{
			title: 'Check in',
			description: 'Insert a place with its map',
			icon: 'map-pin',
			group: 'INSERT',
			keywords: 'checkin location 打卡 位置 地点 地图',
			command: ({ editor, range }) => {
				editor.chain().focus().deleteRange(range).run();
				checkinTrigger?.();
			},
		},
		{
			title: 'Quote',
			description: 'Blockquote',
			icon: 'quote',
			group: 'INSERT',
			command: ({ editor, range }) => {
				editor.chain().focus().deleteRange(range).setBlockquote().run();
			},
		},
		{
			title: 'Code Block',
			description: 'Code snippet',
			icon: 'code',
			group: 'INSERT',
			command: ({ editor, range }) => {
				editor.chain().focus().deleteRange(range).setCodeBlock().run();
			},
		},
		{
			title: 'Divider',
			description: 'Horizontal line',
			icon: 'minus',
			group: 'INSERT',
			command: ({ editor, range }) => {
				editor.chain().focus().deleteRange(range).setHorizontalRule().run();
			},
		},
	];

	return items.filter((item) =>
		item.title.toLowerCase().includes(query.toLowerCase()) ||
		item.description.toLowerCase().includes(query.toLowerCase()) ||
		item.keywords?.includes(query.toLowerCase())
	);
};
