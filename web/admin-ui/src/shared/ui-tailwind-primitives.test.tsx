import { describe, expect, it } from "vitest";
import { render } from "@testing-library/react";
import postcss from "postcss";
import tailwind from "@tailwindcss/postcss";
import {
  AlertDialog, AlertDialogContent, AlertDialogDescription, AlertDialogTitle, Dialog, DialogContent, DialogDescription, DialogTitle,
  Drawer, DrawerContent, DrawerTitle, DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator,
  Popover, PopoverContent, Sheet, SheetContent, SheetTitle, Tooltip, TooltipContent, TooltipProvider,
  Alert, AppLoadingState, AspectRatio, Avatar, Badge, Button, Card, Checkbox, Form, FormDescription, FormField, Image, Input,
  InputOTP, Label, Progress, RadioGroup, RadioGroupItem, ScrollArea, Select, Separator, Skeleton, Slider, Switch, Textarea,
  Toggle, ToggleGroup, ToggleGroupItem, cn, noticeClass,
} from "@openbastion/ui";

// ADR-0166, ADR-0167: the form, feedback, surface and overlay primitives of @openbastion/ui are written in Tailwind utilities on the token
// theme. Two guarantees the rendering bench cannot give on its own: every class they render is a
// utility Tailwind produces (a typo would silently draw nothing), and `cn` arbitrates a caller's
// utilities against the primitive's the way the cascade used to.
const cwd = (globalThis as unknown as { process: { cwd(): string } }).process.cwd();
const entry = `${cwd}/src/app/tailwind-probe.css`;

// CSS.escape for class names (jsdom has none): every character outside [A-Za-z0-9_-] is escaped.
const selectorOf = (name: string) => "." + name.replace(/[^A-Za-z0-9_-]/g, (c) => `\\${c}`);

const overlays = [
  <Dialog defaultOpen><DialogContent><DialogTitle>t</DialogTitle><DialogDescription>d</DialogDescription></DialogContent></Dialog>,
  <AlertDialog defaultOpen><AlertDialogContent><AlertDialogTitle>t</AlertDialogTitle><AlertDialogDescription>d</AlertDialogDescription></AlertDialogContent></AlertDialog>,
  ...(["right", "left", "top", "bottom"] as const).map((side) => <Sheet key={side} defaultOpen><SheetContent side={side}><SheetTitle>{side}</SheetTitle></SheetContent></Sheet>),
  <Drawer defaultOpen><DrawerContent><DrawerTitle>d</DrawerTitle></DrawerContent></Drawer>,
  <Popover defaultOpen><PopoverContent>p</PopoverContent></Popover>,
  <TooltipProvider><Tooltip defaultOpen><TooltipContent>t</TooltipContent></Tooltip></TooltipProvider>,
  <DropdownMenu defaultOpen modal={false}><DropdownMenuContent><DropdownMenuLabel>l</DropdownMenuLabel><DropdownMenuItem>i</DropdownMenuItem><DropdownMenuSeparator /></DropdownMenuContent></DropdownMenu>,
];

const renderedSlots = new Set<string>();

function renderedClasses(): string[] {
  render(
    <>
      {(["primary", "secondary", "danger", "ghost", "icon"] as const).map((v) => <Button key={v} variant={v}>b</Button>)}
      <Form aria-label="f"><FormField id="x" label="X" description="d" error="e" required><Input /></FormField><FormDescription>d</FormDescription></Form>
      <Label>l</Label><Textarea /><Checkbox /><Select><option>a</option></Select><Slider /><Switch /><InputOTP />
      <RadioGroup label="r" orientation="horizontal"><RadioGroupItem value="a" label="A" /></RadioGroup>
      <RadioGroup label="v"><RadioGroupItem value="b" label="B" /></RadioGroup>
      {(["info", "success", "warning", "danger"] as const).map((t) => <Alert key={t} tone={t}>a</Alert>)}
      {(["neutral", "info", "success", "warning", "danger"] as const).map((t) => <Badge key={t} tone={t}>b</Badge>)}
      <div className={noticeClass}>n</div>
      <Toggle>t</Toggle><ToggleGroup type="single"><ToggleGroupItem value="a">a</ToggleGroupItem></ToggleGroup>
      <Card>c</Card><Separator /><Separator orientation="vertical" /><Skeleton />
      {(["square", "video", "photo", "portrait"] as const).map((r) => <AspectRatio key={r} ratio={r}><span>r</span></AspectRatio>)}
      {(["sm", "md", "lg"] as const).map((z) => <Avatar key={z} size={z} fallback="A" />)}
      <Avatar src="/a.png" fallback="A" />
      {(["vertical", "horizontal", "both"] as const).map((a) => <ScrollArea key={a} label={a} axis={a}>s</ScrollArea>)}
      <Image src="/i.png" alt="i" /><Image /><Progress label="p" value={1} />
    </>,
  );
  const names = new Set<string>();
  const collect = () => {
    document.body.querySelectorAll("[class]").forEach((el) => el.classList.forEach((c) => names.add(c)));
    document.body.querySelectorAll("[data-slot]").forEach((el) => renderedSlots.add(el.getAttribute("data-slot")!));
  };
  collect();
  // Overlays render in portals, under document.body, one at a time: a modal dialog that takes the
  // focus closes a non-modal popover or menu opened next to it.
  for (const overlay of overlays) { const { unmount } = render(overlay); collect(); unmount(); }
  return [...names];
}

describe("form, feedback, surface and overlay primitives in Tailwind utilities (ADR-0166, ADR-0167)", () => {
  it("render no .ob-* class, and each control carries its data-slot", () => {
    const names = renderedClasses();
    expect(names.filter((c) => c.startsWith("ob-"))).toEqual([]);
    for (const slot of ["button", "input", "textarea", "label", "checkbox", "select", "form", "form-field", "radio-group", "toggle-group", "alert", "badge",
      "card", "separator", "skeleton", "aspect-ratio", "avatar", "scroll-area", "image", "image-placeholder", "progress",
      "dialog-overlay", "dialog-content", "dialog-title", "dialog-description", "popover-content", "tooltip-content",
      "menu-content", "menu-item", "menu-label", "menu-separator"]) {
      expect(renderedSlots.has(slot), slot).toBe(true);
    }
  });

  it("render only classes the token theme compiles", async () => {
    const names = renderedClasses();
    expect(names.length).toBeGreaterThan(150);
    const source = `@import "./tailwind.css";\n@source not "../..";\n@source inline(${JSON.stringify(names.join(" "))});\n`;
    const css = (await postcss([tailwind()]).process(source, { from: entry })).css;
    // The whole selector, not a prefix of a longer one: `.bg-surfac` is inside `.bg-surface`.
    const compiled = (n: string) => new RegExp(selectorOf(n).replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "(?![A-Za-z0-9_\\\\-])").test(css);
    const missing = names.filter((n) => !compiled(n));
    expect(missing).toEqual([]);
  });

  it("let a caller's utility replace the primitive's, as an application rule used to win", () => {
    const { getByRole } = render(<Button variant="primary" className="px-1 text-sm text-login-accent">go</Button>);
    const classes = getByRole("button").className.split(" ");
    expect(classes).toContain("px-1");
    expect(classes).not.toContain("px-[0.85rem]");
    expect(classes).toContain("text-login-accent");
    expect(classes).not.toContain("text-on-accent"); // the variant's colour gives way too
    expect(classes).toContain("py-[0.45rem]"); // what the caller does not set stays
  });

  it("let a caller's padding replace the card's, and keep its border and shadow", () => {
    const { container } = render(<Card className="p-2">c</Card>);
    const classes = (container.firstElementChild as HTMLElement).className.split(" ");
    expect(classes).toContain("p-2");
    expect(classes).not.toContain("p-[1rem]");
    expect(classes).toEqual(expect.arrayContaining(["border", "border-edge", "[box-shadow:var(--ob-shadow-sm)]"]));
  });

  it("keep the scroll area's overflow next to its axis: the shorthand does not erase the longhands", () => {
    const { getByRole } = render(<ScrollArea label="h" axis="horizontal">s</ScrollArea>);
    expect(getByRole("region").className.split(" ")).toEqual(expect.arrayContaining(["overflow-auto", "overflow-x-auto", "overflow-y-hidden"]));
  });

  it("draw the loading lines with the skeleton's utilities (AppLoadingState keeps its own hooks)", () => {
    const { container } = render(<AppLoadingState label="l" lines={2} />);
    const lines = container.querySelectorAll('[data-slot="skeleton"]');
    expect(lines).toHaveLength(2);
    const { container: alone } = render(<Skeleton />);
    lines.forEach((line) => expect(line.className).toBe((alone.firstElementChild as HTMLElement).className));
  });

  it("let a sheet replace what the dialog content sets, as the later rule won in the cascade", () => {
    render(<Sheet defaultOpen><SheetContent side="right"><SheetTitle>s</SheetTitle></SheetContent></Sheet>);
    const sheet = document.querySelector('[data-variant="sheet"]') as HTMLElement;
    const classes = sheet.className.split(" ");
    expect(classes).toEqual(expect.arrayContaining(["inset-[0_0_0_auto]", "w-[min(28rem,calc(100vw-1.5rem))]", "[transform:translate(-50%,-50%)]", "max-h-[min(85vh,48rem)]"]));
    expect(classes).not.toContain("top-[50%]"); // inset replaces top and left
    expect(classes).not.toContain("left-[50%]");
    expect(classes).not.toContain("w-[min(32rem,calc(100vw-2rem))]");
  });

  it("narrow the alert dialog: its width replaces the dialog's", () => {
    render(<AlertDialog defaultOpen><AlertDialogContent><AlertDialogTitle>a</AlertDialogTitle></AlertDialogContent></AlertDialog>);
    const classes = (document.querySelector('[data-variant="alert"]') as HTMLElement).className.split(" ");
    expect(classes).toContain("w-[min(28rem,calc(100vw-2rem))]");
    expect(classes).not.toContain("w-[min(32rem,calc(100vw-2rem))]");
  });

  it("let a caller's utility win over a primitive's forced-colors adjustment, as the later rule used to", () => {
    // The adjustment lived in primitives.css, before the utilities: a caller's utility of the same
    // property won over it, in forced colours too.
    expect(cn("bg-overlay forced-colors:bg-[Canvas] forced-colors:opacity-[0.8]", "opacity-[0.5]")).toBe("bg-overlay forced-colors:bg-[Canvas] opacity-[0.5]");
    const { container } = render(<Card className="border-danger">c</Card>);
    const classes = (container.firstElementChild as HTMLElement).className.split(" ");
    expect(classes).toContain("border-danger");
    expect(classes).not.toContain("forced-colors:border-[color:CanvasText]");
    // Untouched by the caller, the adjustment stays.
    const { container: plain } = render(<Card className="p-2">c</Card>);
    expect((plain.firstElementChild as HTMLElement).className.split(" ")).toContain("forced-colors:border-[color:CanvasText]");
  });

  it("keep the line height when a caller sets only the size: the tokens' text-* has none", () => {
    expect(cn("leading-[1.25] text-[0.88rem]", "text-sm")).toBe("leading-[1.25] text-sm");
  });

  it("know the token theme's own names", () => {
    expect(cn("text-fg", "text-mfa-heading")).toBe("text-fg text-mfa-heading"); // a size, not a colour
    expect(cn("min-h-[2.5rem]", "min-h-mfa-submit-height")).toBe("min-h-mfa-submit-height");
    expect(cn("rounded-sm", "rounded-login-control")).toBe("rounded-login-control");
  });
});
