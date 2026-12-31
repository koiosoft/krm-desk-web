// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';

import { Checkbox } from './checkbox';
import {
    Dialog,
    DialogClose,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
    DialogTrigger,
} from './dialog';
import { Popover, PopoverContent, PopoverTrigger } from './popover';
import {
    Select,
    SelectContent,
    SelectGroup,
    SelectItem,
    SelectLabel,
    SelectScrollDownButton,
    SelectScrollUpButton,
    SelectSeparator,
    SelectTrigger,
    SelectValue,
} from './select';
import { Separator } from './separator';
import { Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle, SheetTrigger } from './sheet';
import { Tabs, TabsContent, TabsList, TabsTrigger } from './tabs';
import { Textarea } from './textarea';
import { Tooltip, TooltipContent, TooltipTrigger } from './tooltip';

beforeAll(() => {
    if (!HTMLElement.prototype.hasPointerCapture) {
        HTMLElement.prototype.hasPointerCapture = () => false;
    }
    if (!HTMLElement.prototype.setPointerCapture) {
        HTMLElement.prototype.setPointerCapture = () => {};
    }
    if (!HTMLElement.prototype.releasePointerCapture) {
        HTMLElement.prototype.releasePointerCapture = () => {};
    }
    if (!HTMLElement.prototype.scrollIntoView) {
        HTMLElement.prototype.scrollIntoView = () => {};
    }
    if (typeof globalThis.ResizeObserver === 'undefined') {
        globalThis.ResizeObserver = class {
            observe() {}
            unobserve() {}
            disconnect() {}
        };
    }
});

afterEach(() => {
    cleanup();
});

describe('Sheet (UIT002)', () => {
    it('defaults to data-side="right" and merges caller className with data-slot attributes', async () => {
        render(
            <Sheet>
                <SheetTrigger className="custom-trigger">Open sheet</SheetTrigger>
                <SheetContent className="custom-sheet-content">
                    <SheetHeader className="custom-header">
                        <SheetTitle>Sheet Title</SheetTitle>
                        <SheetDescription>Sheet description text</SheetDescription>
                    </SheetHeader>
                    <SheetFooter className="custom-footer">Footer</SheetFooter>
                </SheetContent>
            </Sheet>,
        );

        const trigger = screen.getByRole('button', { name: 'Open sheet' });
        expect(trigger.getAttribute('data-slot')).toBe('sheet-trigger');
        expect(trigger.className).toContain('custom-trigger');

        fireEvent.click(trigger);

        const content = await screen.findByRole('dialog', { name: 'Sheet Title' });
        expect(content.getAttribute('data-slot')).toBe('sheet-content');
        expect(content.getAttribute('data-side')).toBe('right');
        expect(content.className).toContain('custom-sheet-content');
        expect(content.querySelector('[data-slot="sheet-header"]')?.className).toContain('custom-header');
        expect(content.querySelector('[data-slot="sheet-footer"]')?.className).toContain('custom-footer');
        expect(content.querySelector('[data-slot="sheet-title"]')).not.toBeNull();
        expect(content.querySelector('[data-slot="sheet-description"]')).not.toBeNull();
    });

    it('produces data-side="bottom" when side="bottom"', async () => {
        render(
            <Sheet defaultOpen>
                <SheetContent side="bottom">
                    <SheetTitle>Bottom Sheet</SheetTitle>
                    <SheetDescription>Bottom drawer content</SheetDescription>
                </SheetContent>
            </Sheet>,
        );

        const content = await screen.findByRole('dialog', { name: 'Bottom Sheet' });
        expect(content.getAttribute('data-side')).toBe('bottom');
        expect(content.className).toContain('bottom-0');
    });

    it('renders distinguishable directional variants for right, left, top, and bottom', () => {
        const sides = ['right', 'left', 'top', 'bottom'] as const;
        const expectedClass: Record<(typeof sides)[number], string> = {
            right: 'right-0',
            left: 'left-0',
            top: 'top-0',
            bottom: 'bottom-0',
        };
        const classSnapshots = new Set<string>();

        for (const side of sides) {
            const { unmount } = render(
                <Sheet defaultOpen>
                    <SheetContent side={side}>
                        <SheetTitle>{`Sheet ${side}`}</SheetTitle>
                        <SheetDescription>{`Description ${side}`}</SheetDescription>
                    </SheetContent>
                </Sheet>,
            );

            const content = screen.getByRole('dialog', { name: `Sheet ${side}` });
            expect(content.getAttribute('data-side')).toBe(side);
            expect(content.className).toContain(expectedClass[side]);
            classSnapshots.add(content.className);
            unmount();
        }

        expect(classSnapshots.size).toBe(sides.length);
    });
});

describe('Dialog (UIT002)', () => {
    it('retains accessible title, description, trigger, and dismissal behavior', async () => {
        render(
            <Dialog>
                <DialogTrigger className="custom-dialog-trigger">Open dialog</DialogTrigger>
                <DialogContent className="custom-dialog-content">
                    <DialogHeader>
                        <DialogTitle>Confirm Action</DialogTitle>
                        <DialogDescription>This action cannot be undone.</DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <DialogClose>Cancel</DialogClose>
                    </DialogFooter>
                </DialogContent>
            </Dialog>,
        );

        const trigger = screen.getByRole('button', { name: 'Open dialog' });
        expect(trigger.getAttribute('data-slot')).toBe('dialog-trigger');
        expect(trigger.className).toContain('custom-dialog-trigger');
        expect(screen.queryByRole('dialog')).toBeNull();

        fireEvent.click(trigger);

        const dialog = await screen.findByRole('dialog', { name: 'Confirm Action' });
        expect(dialog.getAttribute('data-slot')).toBe('dialog-content');
        expect(dialog.className).toContain('custom-dialog-content');
        expect(dialog.getAttribute('aria-describedby')).toBeTruthy();
        expect(screen.getByText('This action cannot be undone.')).toBeTruthy();
        expect(dialog.querySelector('[data-slot="dialog-header"]')).not.toBeNull();
        expect(dialog.querySelector('[data-slot="dialog-footer"]')).not.toBeNull();
        expect(dialog.querySelector('[data-slot="dialog-title"]')).not.toBeNull();
        expect(dialog.querySelector('[data-slot="dialog-description"]')).not.toBeNull();

        fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
        await waitFor(() => {
            expect(screen.queryByRole('dialog')).toBeNull();
        });

        fireEvent.click(trigger);
        await screen.findByRole('dialog', { name: 'Confirm Action' });
        fireEvent.keyDown(document.activeElement ?? dialog, { key: 'Escape' });
        await waitFor(() => {
            expect(screen.queryByRole('dialog')).toBeNull();
        });
    });
});

describe('Select (UIT003)', () => {
    it('supports selection by click and keyboard navigation with data-slot and className merging', async () => {
        const onValueChange = vi.fn();

        render(
            <Select onValueChange={onValueChange}>
                <SelectTrigger className="custom-select-trigger" aria-label="Channel">
                    <SelectValue placeholder="Choose channel" />
                </SelectTrigger>
                <SelectContent className="custom-select-content">
                    <SelectGroup>
                        <SelectLabel>Channels</SelectLabel>
                        <SelectItem value="email" className="custom-select-item">
                            Email
                        </SelectItem>
                        <SelectSeparator />
                        <SelectItem value="chat">Chat</SelectItem>
                    </SelectGroup>
                </SelectContent>
            </Select>,
        );

        const trigger = screen.getByRole('combobox', { name: 'Channel' });
        expect(trigger.getAttribute('data-slot')).toBe('select-trigger');
        expect(trigger.className).toContain('custom-select-trigger');

        fireEvent.click(trigger);
        const listbox = await screen.findByRole('listbox');
        expect(listbox.getAttribute('data-slot')).toBe('select-content');
        expect(listbox.className).toContain('custom-select-content');
        expect(listbox.querySelector('[data-slot="select-label"]')).not.toBeNull();
        expect(listbox.querySelector('[data-slot="select-separator"]')).not.toBeNull();

        const emailOption = screen.getByRole('option', { name: 'Email' });
        expect(emailOption.getAttribute('data-slot')).toBe('select-item');
        expect(emailOption.className).toContain('custom-select-item');
        fireEvent.click(emailOption);

        expect(onValueChange).toHaveBeenCalledWith('email');
        expect(trigger.textContent).toContain('Email');

        fireEvent.keyDown(trigger, { key: 'ArrowDown' });
        await screen.findByRole('listbox');
        const chatOption = screen.getByRole('option', { name: 'Chat' });
        fireEvent.focus(chatOption);
        fireEvent.keyDown(chatOption, { key: 'Enter' });

        await waitFor(() => {
            expect(onValueChange).toHaveBeenCalledWith('chat');
        });
    });

    it('prevents selecting a disabled SelectItem', async () => {
        const onValueChange = vi.fn();

        render(
            <Select onValueChange={onValueChange}>
                <SelectTrigger aria-label="Channel">
                    <SelectValue placeholder="Choose channel" />
                </SelectTrigger>
                <SelectContent>
                    <SelectItem value="email" disabled>
                        Email
                    </SelectItem>
                    <SelectItem value="chat">Chat</SelectItem>
                </SelectContent>
            </Select>,
        );

        const trigger = screen.getByRole('combobox', { name: 'Channel' });
        fireEvent.click(trigger);
        await screen.findByRole('listbox');

        const disabledOption = screen.getByRole('option', { name: 'Email' });
        expect(disabledOption.getAttribute('aria-disabled')).toBe('true');
        fireEvent.click(disabledOption);

        expect(onValueChange).not.toHaveBeenCalled();
        expect(trigger.textContent).toContain('Choose channel');
    });

    it('supports Home and End keyboard navigation inside an open Select', async () => {
        const onValueChange = vi.fn();

        render(
            <Select onValueChange={onValueChange}>
                <SelectTrigger aria-label="Channel">
                    <SelectValue placeholder="Choose channel" />
                </SelectTrigger>
                <SelectContent>
                    <SelectItem value="email">Email</SelectItem>
                    <SelectItem value="chat">Chat</SelectItem>
                    <SelectItem value="whatsapp">WhatsApp</SelectItem>
                </SelectContent>
            </Select>,
        );

        const trigger = screen.getByRole('combobox', { name: 'Channel' });
        fireEvent.click(trigger);
        const listbox = await screen.findByRole('listbox');

        fireEvent.keyDown(listbox, { key: 'End' });
        await waitFor(() => {
            const whatsappOption = screen.getByRole('option', { name: 'WhatsApp' });
            expect(whatsappOption.getAttribute('data-highlighted')).toBe('');
        });

        fireEvent.keyDown(listbox, { key: 'Home' });
        await waitFor(() => {
            const emailOption = screen.getByRole('option', { name: 'Email' });
            expect(emailOption.getAttribute('data-highlighted')).toBe('');
        });
    });

    it('exports and composes SelectScrollUpButton and SelectScrollDownButton cleanly inside SelectContent', async () => {
        expect(typeof SelectScrollUpButton).toBe('function');
        expect(typeof SelectScrollDownButton).toBe('function');

        render(
            <Select defaultOpen>
                <SelectTrigger aria-label="Scrollable Channel">
                    <SelectValue placeholder="Choose channel" />
                </SelectTrigger>
                <SelectContent>
                    <SelectScrollUpButton className="custom-scroll-up" />
                    <SelectItem value="email">Email</SelectItem>
                    <SelectItem value="chat">Chat</SelectItem>
                    <SelectScrollDownButton className="custom-scroll-down" />
                </SelectContent>
            </Select>,
        );

        const listbox = await screen.findByRole('listbox');
        expect(listbox.getAttribute('data-slot')).toBe('select-content');
        expect(screen.getByRole('option', { name: 'Email' })).toBeTruthy();
        expect(screen.getByRole('option', { name: 'Chat' })).toBeTruthy();
    });
});

describe('Tabs (UIT003)', () => {
    it('switches trigger and content panels with data-slot and className merging', () => {
        render(
            <Tabs defaultValue="account" className="custom-tabs">
                <TabsList className="custom-tabs-list">
                    <TabsTrigger value="account" className="custom-tabs-trigger">
                        Account
                    </TabsTrigger>
                    <TabsTrigger value="security">Security</TabsTrigger>
                </TabsList>
                <TabsContent value="account" className="custom-tabs-content">
                    Account details
                </TabsContent>
                <TabsContent value="security">Security settings</TabsContent>
            </Tabs>,
        );

        const root = document.querySelector('[data-slot="tabs"]');
        expect(root?.className).toContain('custom-tabs');
        const list = screen.getByRole('tablist');
        expect(list.getAttribute('data-slot')).toBe('tabs-list');
        expect(list.className).toContain('custom-tabs-list');

        const accountTab = screen.getByRole('tab', { name: 'Account' });
        const securityTab = screen.getByRole('tab', { name: 'Security' });
        expect(accountTab.getAttribute('data-slot')).toBe('tabs-trigger');
        expect(accountTab.className).toContain('custom-tabs-trigger');
        expect(accountTab.getAttribute('aria-selected')).toBe('true');

        const accountPanel = screen.getByRole('tabpanel', { name: 'Account' });
        expect(accountPanel.getAttribute('data-slot')).toBe('tabs-content');
        expect(accountPanel.className).toContain('custom-tabs-content');
        expect(screen.getByText('Account details')).toBeTruthy();

        fireEvent.mouseDown(securityTab, { button: 0, ctrlKey: false });
        fireEvent.click(securityTab);
        expect(securityTab.getAttribute('aria-selected')).toBe('true');
        expect(screen.getByText('Security settings')).toBeTruthy();
    });
});

describe('Checkbox (UIT003)', () => {
    it('supports checked, indeterminate, and disabled states with data-slot and className merging', () => {
        const onCheckedChange = vi.fn();

        const { rerender } = render(
            <Checkbox
                aria-label="Accept terms"
                className="custom-checkbox"
                checked={false}
                onCheckedChange={onCheckedChange}
            />,
        );

        const checkbox = screen.getByRole('checkbox', { name: 'Accept terms' });
        expect(checkbox.getAttribute('data-slot')).toBe('checkbox');
        expect(checkbox.className).toContain('custom-checkbox');
        expect(checkbox.getAttribute('data-state')).toBe('unchecked');

        fireEvent.click(checkbox);
        expect(onCheckedChange).toHaveBeenCalledWith(true);

        rerender(<Checkbox aria-label="Accept terms" checked="indeterminate" onCheckedChange={onCheckedChange} />);
        expect(checkbox.getAttribute('data-state')).toBe('indeterminate');
        expect(checkbox.getAttribute('aria-checked')).toBe('mixed');
        expect(checkbox.querySelector('[data-slot="checkbox-indicator"]')).not.toBeNull();

        rerender(<Checkbox aria-label="Accept terms" checked disabled onCheckedChange={onCheckedChange} />);
        expect(checkbox.getAttribute('data-state')).toBe('checked');
        expect((checkbox as HTMLButtonElement).disabled).toBe(true);
    });
});

describe('Textarea (UIT003)', () => {
    it('forwards native input and disabled props with data-slot and className merging', () => {
        const onChange = vi.fn();

        const { rerender } = render(
            <Textarea
                aria-label="Reply body"
                className="custom-textarea"
                placeholder="Type a reply"
                value=""
                onChange={onChange}
            />,
        );

        const textarea = screen.getByRole('textbox', { name: 'Reply body' }) as HTMLTextAreaElement;
        expect(textarea.getAttribute('data-slot')).toBe('textarea');
        expect(textarea.className).toContain('custom-textarea');

        fireEvent.change(textarea, { target: { value: 'Hello world' } });
        expect(onChange).toHaveBeenCalledTimes(1);

        rerender(<Textarea aria-label="Reply body" disabled />);
        expect(textarea.disabled).toBe(true);
    });

    it('forwards defaultValue properly', () => {
        render(<Textarea aria-label="Notes" defaultValue="Initial note" />);

        const textarea = screen.getByRole('textbox', { name: 'Notes' }) as HTMLTextAreaElement;
        expect(textarea.value).toBe('Initial note');
    });
});

describe('Separator (UIT003)', () => {
    it('renders horizontal default and vertical orientation with data-slot and className merging', () => {
        const { rerender } = render(<Separator className="custom-separator" />);
        const separator = document.querySelector('[data-slot="separator"]');
        expect(separator).not.toBeNull();
        expect(separator?.getAttribute('data-orientation')).toBe('horizontal');
        expect(separator?.className).toContain('custom-separator');

        rerender(<Separator orientation="vertical" className="vertical-sep" />);
        expect(separator?.getAttribute('data-orientation')).toBe('vertical');
        expect(separator?.className).toContain('vertical-sep');
    });
});

describe('Popover (UIT003)', () => {
    it('opens and closes content via trigger with data-slot and className merging', async () => {
        render(
            <Popover>
                <PopoverTrigger className="custom-popover-trigger">Open popover</PopoverTrigger>
                <PopoverContent className="custom-popover-content">Popover body</PopoverContent>
            </Popover>,
        );

        const trigger = screen.getByRole('button', { name: 'Open popover' });
        expect(trigger.getAttribute('data-slot')).toBe('popover-trigger');
        expect(trigger.className).toContain('custom-popover-trigger');
        expect(screen.queryByText('Popover body')).toBeNull();

        fireEvent.click(trigger);
        const content = await screen.findByText('Popover body');
        expect(content.getAttribute('data-slot')).toBe('popover-content');
        expect(content.className).toContain('custom-popover-content');

        fireEvent.click(trigger);
        await waitFor(() => {
            expect(screen.queryByText('Popover body')).toBeNull();
        });
    });
});

describe('Tooltip (UIT003)', () => {
    it('renders content when trigger is focused with data-slot and className merging', async () => {
        render(
            <Tooltip>
                <TooltipTrigger className="custom-tooltip-trigger">Hover me</TooltipTrigger>
                <TooltipContent className="custom-tooltip-content">Tooltip help</TooltipContent>
            </Tooltip>,
        );

        const trigger = screen.getByRole('button', { name: 'Hover me' });
        expect(trigger.getAttribute('data-slot')).toBe('tooltip-trigger');
        expect(trigger.className).toContain('custom-tooltip-trigger');

        fireEvent.focus(trigger);
        const tooltip = await screen.findByRole('tooltip');
        expect(tooltip.textContent).toContain('Tooltip help');
        const content = document.querySelector('[data-slot="tooltip-content"]');
        expect(content).not.toBeNull();
        expect(content?.className).toContain('custom-tooltip-content');
    });
});
