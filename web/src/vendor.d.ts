// The types of dompurify, whose code (.mjs) and types (.d.mts) cannot share
// one paths entry in tsconfig.json.
declare module "dompurify" {
  export * from "dompurify-types";
  export { default } from "dompurify-types";
}

// The parts of SortableJS that Lorek uses. The package ships no types, and
// @types/sortablejs is a separate package that is not vendored.
declare module "sortablejs" {
  export interface SortableEvent extends Event {
    item: HTMLElement;
    from: HTMLElement;
    to: HTMLElement;
    oldIndex?: number;
    newIndex?: number;
    items: HTMLElement[];
  }
  // MoveEvent is what onMove gets while an item is dragged.
  export interface MoveEvent extends Event {
    dragged: HTMLElement;
    from: HTMLElement;
    to: HTMLElement;
    // the item, or empty list, it would go beside
    related: HTMLElement;
  }
  export interface Options {
    group?: string | { name: string; pull?: boolean | "clone"; put?: boolean };
    handle?: string;
    draggable?: string;
    animation?: number;
    delay?: number;
    delayOnTouchOnly?: boolean;
    multiDrag?: boolean;
    selectedClass?: string;
    ghostClass?: string;
    chosenClass?: string;
    dragClass?: string;
    avoidImplicitDeselect?: boolean;
    // fills in what a native drag carries; not called for a touch
    setData?: (data: DataTransfer, item: HTMLElement) => void;
    // the item is pressed, before it is dragged
    onChoose?: (event: SortableEvent) => void;
    onStart?: (event: SortableEvent) => void;
    // the item went to another place, while it is still dragged
    onChange?: (event: SortableEvent) => void;
    onEnd?: (event: SortableEvent) => void;
    // returning false cancels the move
    onMove?: (event: MoveEvent) => boolean | -1 | 1 | void;
    onSelect?: (event: SortableEvent) => void;
    onDeselect?: (event: SortableEvent) => void;
  }
  export default class Sortable {
    constructor(el: HTMLElement, options?: Options);
    static create(el: HTMLElement, options?: Options): Sortable;
    static mount(...plugins: unknown[]): void;
    // select and deselect are added by the MultiDrag plugin.
    static utils: { select(el: HTMLElement): void; deselect(el: HTMLElement): void };
    // the copy that follows a touch, or null in a native drag
    static ghost: HTMLElement | null;
    // moves made between the two are animated
    captureAnimationState(): void;
    animateAll(): void;
    toArray(): string[];
    destroy(): void;
  }
  export class MultiDrag {}
}
