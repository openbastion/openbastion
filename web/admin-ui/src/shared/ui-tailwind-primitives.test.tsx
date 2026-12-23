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
  Accordion, AccordionContent, AccordionItem, AccordionTrigger, Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage,
  BreadcrumbSeparator, Collapsible, CollapsibleContent, CollapsibleTrigger, Command, CommandEmpty, CommandGroup, CommandInput, CommandItem,
  CommandList, CommandSeparator, ContextMenu, ContextMenuTrigger, Menubar, MenubarMenu, MenubarTrigger, NavigationMenu, NavigationMenuContent,
  NavigationMenuItem, NavigationMenuLink, NavigationMenuList, NavigationMenuTrigger, NavigationMenuViewport, Pagination, PaginationContent,
  PaginationEllipsis, PaginationItem, PaginationLink, Sidebar, SidebarContent, SidebarFooter, SidebarGroup, SidebarGroupLabel, SidebarHeader,
  SidebarMenu, SidebarMenuButton, SidebarMenuItem, SidebarMenuLink, Tabs, TabsContent, TabsList, TabsTrigger,
  Calendar, Carousel, Chart, Resizable, Table, TableBody, TableCaption, TableCell, TableFooter, TableHead, TableHeader, TableRow, Toast, ToastProvider, Toaster,
  AppCapabilityButton, AppConfirmDialog, AppPage,
  emptyStateClass, formCardClass, formFieldsClass, noteClass, pagerClass, panelClass, sectionHeadingClass, statCardClass, statDetailClass,
  statGridClass, statLabelClass, statTotalClass, statValueClass, surfaceClass,
  dataTableClass, detailListClass, filterBarClass, filterHelpClass, savedViewFormClass, savedViewsClass, tableWrapClass,
} from "@openbastion/ui";
import { remoteScreenCanvasClass, remoteScreenHudClass } from "@openbastion/ui";
import { FormCard } from "./ui/FormCard";
import { simulatedBadgeClass } from "../pages/mockup/mockup-classes";

// ADR-0166, ADR-0167: the form, feedback, surface, overlay, navigation, content, page and screen primitives of @openbastion/ui are written in Tailwind utilities on the token
// theme. Two guarantees the rendering bench cannot give on its own: every class they render is a
// utility Tailwind produces (a typo would silently draw nothing), and `cn` arbitrates a caller's
// utilities against the primitive's the way the cascade used to.
const cwd = (globalThis as unknown as { process: { cwd(): string } }).process.cwd();
const entry = `${cwd}/src/app/tailwind-probe.css`;

// CSS.escape for class names (jsdom has none): every character outside [A-Za-z0-9_-] is escaped.
const selectorOf = (name: string) => "." + name.replace(/[^A-Za-z0-9_-]/g, (c) => `\\${c}`);
// The whole selector, not a prefix of a longer one: `.bg-surfac` is inside `.bg-surface`.
const compiledIn = (css: string, name: string) => new RegExp(selectorOf(name).replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "(?![A-Za-z0-9_\\\\-])").test(css);

const overlays = [
  <Dialog defaultOpen><DialogContent><DialogTitle>t</DialogTitle><DialogDescription>d</DialogDescription></DialogContent></Dialog>,
  <AlertDialog defaultOpen><AlertDialogContent><AlertDialogTitle>t</AlertDialogTitle><AlertDialogDescription>d</AlertDialogDescription></AlertDialogContent></AlertDialog>,
  ...(["right", "left", "top", "bottom"] as const).map((side) => <Sheet key={side} defaultOpen><SheetContent side={side}><SheetTitle>{side}</SheetTitle></SheetContent></Sheet>),
  <Drawer defaultOpen><DrawerContent><DrawerTitle>d</DrawerTitle></DrawerContent></Drawer>,
  <Popover defaultOpen><PopoverContent>p</PopoverContent></Popover>,
  <TooltipProvider><Tooltip defaultOpen><TooltipContent>t</TooltipContent></Tooltip></TooltipProvider>,
  <AppConfirmDialog title="t" description="d" confirmLabel="c" cancelLabel="a" workingLabel="w" onConfirm={async () => true} onCancel={() => {}} />,
  <DropdownMenu defaultOpen modal={false}><DropdownMenuContent><DropdownMenuLabel>l</DropdownMenuLabel><DropdownMenuItem>i</DropdownMenuItem><DropdownMenuSeparator /></DropdownMenuContent></DropdownMenu>,
];

const renderedSlots = new Set<string>();
// The screens' classes (family 8), rendered here so the theme and the build's scan check them too.
const screenClasses = [surfaceClass, formCardClass, formFieldsClass, pagerClass, panelClass, statGridClass, statCardClass, statLabelClass,
  statValueClass, statTotalClass, statDetailClass, emptyStateClass, noteClass, sectionHeadingClass,
  // The data tables', filters' and detail lists' classes (family 9).
  tableWrapClass, dataTableClass, filterBarClass, filterHelpClass, savedViewsClass, savedViewFormClass, detailListClass];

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
      <Accordion type="single" defaultValue="a"><AccordionItem value="a"><AccordionTrigger>a</AccordionTrigger><AccordionContent>c</AccordionContent></AccordionItem></Accordion>
      <Collapsible defaultOpen><CollapsibleTrigger><button type="button">t</button></CollapsibleTrigger><CollapsibleContent>c</CollapsibleContent></Collapsible>
      <Breadcrumb><BreadcrumbList><BreadcrumbItem><BreadcrumbLink href="/">a</BreadcrumbLink></BreadcrumbItem><BreadcrumbSeparator /><BreadcrumbItem><BreadcrumbPage>b</BreadcrumbPage></BreadcrumbItem></BreadcrumbList></Breadcrumb>
      <Tabs defaultValue="a"><TabsList><TabsTrigger value="a">a</TabsTrigger><TabsTrigger value="b">b</TabsTrigger></TabsList><TabsContent value="a">c</TabsContent></Tabs>
      <Menubar><MenubarMenu><MenubarTrigger>m</MenubarTrigger></MenubarMenu></Menubar>
      <NavigationMenu defaultValue="a"><NavigationMenuList><NavigationMenuItem value="a"><NavigationMenuTrigger>n</NavigationMenuTrigger><NavigationMenuContent><NavigationMenuLink href="/">l</NavigationMenuLink></NavigationMenuContent></NavigationMenuItem></NavigationMenuList></NavigationMenu>
      {/* Closed: an open viewport measures its content with ResizeObserver, which jsdom lacks. */}
      <NavigationMenu><NavigationMenuViewport /></NavigationMenu>
      <ContextMenu><ContextMenuTrigger>c</ContextMenuTrigger></ContextMenu>
      {(["left", "right"] as const).map((side) => (
        <Sidebar key={side} side={side} collapsed={side === "right"} label={side}>
          <SidebarHeader>h</SidebarHeader>
          <SidebarContent><SidebarGroup><SidebarGroupLabel>g</SidebarGroupLabel><SidebarMenu><SidebarMenuItem><SidebarMenuButton active>b</SidebarMenuButton></SidebarMenuItem><SidebarMenuItem><SidebarMenuLink href="/">l</SidebarMenuLink></SidebarMenuItem></SidebarMenu></SidebarGroup></SidebarContent>
          <SidebarFooter>f</SidebarFooter>
        </Sidebar>
      ))}
      <Pagination><PaginationContent><PaginationItem><PaginationLink isActive>1</PaginationLink></PaginationItem><PaginationItem><PaginationEllipsis /></PaginationItem></PaginationContent></Pagination>
      <Command><CommandInput aria-label="q" /><CommandList><CommandGroup><CommandItem value="a">a</CommandItem></CommandGroup><CommandSeparator /><CommandEmpty /></CommandList></Command>
      <Calendar aria-label="d" />
      <Carousel label="c" items={["a", "b"]} />
      {(["bar", "line"] as const).map((t) => <Chart key={t} type={t} title={t} description="d" data={[{ label: "a", value: 1 }, { label: "b", value: 2 }]} />)}
      {(["horizontal", "vertical", "both"] as const).map((a) => <Resizable key={a} axis={a} label={a}>r</Resizable>)}
      <ToastProvider><Toaster /></ToastProvider>
      {(["default", "success", "warning", "danger"] as const).map((v) => <Toast key={v} variant={v} title={v} description="d" onDismiss={() => {}} duration={0} />)}
      <AppPage title="p" subtitle="s" hints={["a"]} actions={<Button>a</Button>}>c</AppPage>
      <AppPage title="q" hints={["a", "b"]} hintsLabel="h">c</AppPage>
      <AppCapabilityButton allowed={false} reason="r">b</AppCapabilityButton>
      {screenClasses.map((c) => <div key={c} className={c}>s</div>)}
      <FormCard label="f" title="t" hint="h" submitLabel="s" onSubmit={() => {}}>w</FormCard>
      <Table><TableCaption>c</TableCaption><TableHeader><TableRow><TableHead>h</TableHead></TableRow></TableHeader><TableBody><TableRow><TableCell>c</TableCell></TableRow></TableBody><TableFooter><TableRow><TableCell>f</TableCell></TableRow></TableFooter></Table>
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

describe("form, feedback, surface, overlay, navigation, content, page and screen primitives in Tailwind utilities (ADR-0166, ADR-0167)", () => {
  it("render no .ob-* class, and each control carries its data-slot", () => {
    const names = renderedClasses();
    expect(names.filter((c) => c.startsWith("ob-"))).toEqual([]);
    for (const slot of ["button", "input", "textarea", "label", "checkbox", "select", "form", "form-field", "radio-group", "toggle-group", "alert", "badge",
      "card", "separator", "skeleton", "aspect-ratio", "avatar", "scroll-area", "image", "image-placeholder", "progress",
      "dialog-overlay", "dialog-content", "dialog-title", "dialog-description", "popover-content", "tooltip-content",
      "menu-content", "menu-item", "menu-label", "menu-separator",
      "accordion", "accordion-item", "accordion-header", "accordion-trigger", "accordion-content", "collapsible", "collapsible-content",
      "breadcrumb", "breadcrumb-list", "breadcrumb-item", "breadcrumb-link", "breadcrumb-page", "breadcrumb-separator",
      "tabs", "tabs-list", "tabs-trigger", "tabs-content", "menubar", "menubar-trigger", "navigation-menu", "navigation-menu-list",
      "navigation-menu-item", "navigation-menu-trigger", "navigation-menu-content", "navigation-menu-link", "navigation-menu-viewport",
      "context-menu-trigger", "sidebar", "sidebar-header", "sidebar-content", "sidebar-footer", "sidebar-group", "sidebar-group-label",
      "sidebar-menu", "sidebar-menu-item", "sidebar-menu-button", "sidebar-menu-link", "pagination", "pagination-content", "pagination-item",
      "pagination-link", "pagination-ellipsis", "command", "command-input", "command-list", "command-group", "command-item",
      "command-separator", "command-empty", "calendar", "carousel", "carousel-viewport", "carousel-slide", "carousel-controls",
      "carousel-control", "chart", "chart-bar", "chart-line", "chart-label", "resizable", "toaster", "toast", "toast-copy", "toast-title",
      "toast-description", "toast-close", "table-container", "table", "table-caption", "table-header", "table-body", "table-footer",
      "table-row", "table-head", "table-cell", "page", "page-header", "page-heading", "page-actions", "page-hints", "page-subtitle", "hint", "gated-action",
      "form-actions"]) {
      expect(renderedSlots.has(slot), slot).toBe(true);
    }
  });

  it("render only classes the token theme compiles", async () => {
    const names = renderedClasses();
    expect(names.length).toBeGreaterThan(150);
    const source = `@import "./tailwind.css";\n@source not "../..";\n@source inline(${JSON.stringify(names.join(" "))});\n`;
    const css = (await postcss([tailwind()]).process(source, { from: entry })).css;
    expect(names.filter((n) => !compiledIn(css, n))).toEqual([]);
  });

  it("render only classes the application's build finds by scanning the sources", async () => {
    // The test above hands Tailwind each rendered class whole. The build does not: it scans the
    // sources, and a class assembled by interpolation (`${narrow}flex-wrap`) is never seen whole
    // there, so never built (found by the navigation bench at 700 px).
    const names = renderedClasses();
    const css = (await postcss([tailwind()]).process('@import "./tailwind.css";\n', { from: entry })).css;
    expect(names.filter((n) => !compiledIn(css, n))).toEqual([]);
  });

  it("build every class of the screens' class modules by scanning the sources, none assembled from a prefix", async () => {
    // A screen's classes live in a module next to it (`*-classes.ts`). A class assembled there by
    // interpolation (`${prefix}[grid-column:3]`) is never seen whole by the scan, so never built:
    // the account filter's `@media` variants were all missing at 500 px (ADR-0167, family 13).
    // ADR-0195: the simulated screens' module is built in the demonstration's sheet, and only there.
    const modules = Object.entries(import.meta.glob<Record<string, unknown>>("../**/*-classes.ts", { eager: true }));
    const simulated = ([path]: [string, unknown]) => path.includes("/pages/mockup/");
    const classesOf = (entries: typeof modules) => [...new Set(entries.flatMap(([, m]) => Object.values(m))
      .filter((v): v is string => typeof v === "string").flatMap((v) => v.split(/\s+/)).filter(Boolean))];
    const names = classesOf(modules.filter((m) => !simulated(m)));
    const simulatedNames = classesOf(modules.filter(simulated));
    expect(modules.length).toBeGreaterThanOrEqual(4);
    expect(names.length).toBeGreaterThan(100);
    expect(simulatedNames.length).toBeGreaterThan(10);
    const css = (await postcss([tailwind()]).process('@import "./tailwind.css";\n', { from: entry })).css;
    expect(names.filter((n) => !compiledIn(css, n))).toEqual([]);
    expect(compiledIn(css, simulatedBadgeClass)).toBe(false);
    const demonstration = (await postcss([tailwind()]).process('@import "tailwindcss/utilities.css" source(none);\n@import "@openbastion/design-tokens/tailwind.css";\n@source "../pages/mockup";\n', { from: entry })).css;
    expect(simulatedNames.filter((n) => !compiledIn(demonstration, n))).toEqual([]);
  });

  it("round the screen's floating controls below 760 px with the medium radius token, 6 px, without a theme variable (owner's choice, 18 December 2026)", async () => {
    // Below 760 px the controls asked for a radius foundation.css never defined: their corners were
    // square, written 0 by family 37. The owner chose 6 px, as for the account filter (family 13):
    // `rounded-md`, which `@theme inline` compiles to the `--ob-radius-md` token itself.
    const classes = remoteScreenHudClass.split(" ");
    expect(classes).toContain("[@media(max-width:760px)]:rounded-md");
    // One radius only below 760 px. The prefix is not a whole class, so Tailwind builds nothing from it.
    expect(classes.filter((c) => c.startsWith("[@media(max-width:760px)]:[border-radius"))).toEqual([]);
    const root = (await postcss([tailwind()]).process('@import "./tailwind.css";\n', { from: entry })).root;
    const found: string[] = [];
    root.walkRules((rule) => {
      if (rule.selector !== ".\\[\\@media\\(max-width\\:760px\\)\\]\\:rounded-md") return;
      const media = rule.parent?.type === "atrule" ? (rule.parent as unknown as { params: string }).params : "";
      rule.walkDecls((d) => { found.push(`${media} ${d.prop}: ${d.value}`); });
    });
    expect(found).toEqual(["(max-width:760px) border-radius: var(--ob-radius-md)"]);
  });

  it("outline the screen's focused canvas in Highlight under forced colors, after its accent outline (ADR-0167, family 39)", async () => {
    // `.screen-canvas:focus-visible` drew an accent outline, and the forced-colors block, later in the
    // sheet, the same selector in Highlight. Both are variants of the canvas now, at the same weight:
    // the forced-colors one must come after the accent one in the built CSS, inside its media block.
    const classes = remoteScreenCanvasClass.split(" ");
    expect(classes).toContain("forced-colors:focus-visible:[outline:2px_solid_Highlight]");
    const root = (await postcss([tailwind()]).process('@import "./tailwind.css";\n', { from: entry })).root;
    const order: string[] = [];
    root.walkDecls("outline", (d) => {
      const rule = d.parent as unknown as { selector?: string; parent?: { type: string; params?: string } };
      if (!rule.selector?.includes(":focus-visible")) return;
      const media = rule.parent?.type === "atrule" ? rule.parent.params ?? "" : "";
      if (d.value === "2px solid var(--ob-color-chrome-accent)") order.push(`accent ${media}`.trim());
      if (d.value === "2px solid Highlight" && rule.selector.includes("forced-colors")) order.push(`forced ${media}`);
    });
    expect(order).toEqual(["accent", "forced (forced-colors: active)"]);
  });

  it("write no variable of the Tailwind theme on :root: a source names none, not even in a comment", async () => {
    // `@theme inline` writes no theme variable; but a source that names one (a class's
    // `var(--…)`, or a comment) makes Tailwind write it on `:root, :host`. That defined the medium
    // radius foundation.css never defined, and rounded the account filter rules' square corners
    // (ADR-0167, family 13, found by the bench); it would also redefine foundation.css's legacy aliases.
    const css = (await postcss([tailwind()]).process('@import "./tailwind.css";\n', { from: entry })).css;
    expect(css.match(/:root,\s*:host\s*\{[^}]*\}/g) ?? []).toEqual([]);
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
    expect(classes).toEqual(expect.arrayContaining(["inset-[0_0_0_auto]", "w-[min(28rem,calc(100vw-1.5rem))]", "[transform:none]", "max-h-none", "rounded-none", "content-start"]));
    expect(classes).not.toContain("top-[50%]"); // inset replaces top and left
    expect(classes).not.toContain("left-[50%]");
    expect(classes).not.toContain("w-[min(32rem,calc(100vw-2rem))]");
    // The dialog's centring would push an inset-anchored sheet half off the screen.
    expect(classes).not.toContain("[transform:translate(-50%,-50%)]");
    expect(classes).not.toContain("max-h-[min(85vh,48rem)]");
    expect(classes).not.toContain("rounded-lg");
  });

  it("keep top and bottom sheets and the drawer in place: no centring translate", () => {
    render(<>
      <Sheet defaultOpen><SheetContent side="bottom"><SheetTitle>b</SheetTitle></SheetContent></Sheet>
      <Drawer defaultOpen><DrawerContent><DrawerTitle>d</DrawerTitle></DrawerContent></Drawer>
    </>);
    for (const selector of ['[data-variant="sheet"]', '[data-variant="drawer"]']) {
      const classes = (document.querySelector(selector) as HTMLElement).className.split(" ");
      expect(classes).toContain("[transform:none]");
      expect(classes).not.toContain("[transform:translate(-50%,-50%)]");
    }
    expect((document.querySelector('[data-variant="sheet"]') as HTMLElement).className.split(" ")).toContain("max-h-[80vh]");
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

  it("let a caller's width win over the sidebar's narrow-viewport width, as it won over the @media rule", () => {
    const { getByRole } = render(<Sidebar label="s" className="w-[20rem]">s</Sidebar>);
    const classes = getByRole("complementary").className.split(" ");
    expect(classes).toContain("w-[20rem]");
    expect(classes).not.toContain("[@media(max-width:48rem)]:w-[min(18rem,85vw)]");
    expect(classes).toContain("data-collapsed:w-[4rem]"); // (0,2,0) beat the caller's utility, and still does
    const { getAllByRole } = render(<Sidebar label="t">t</Sidebar>);
    expect(getAllByRole("complementary")[1].className.split(" ")).toContain("[@media(max-width:48rem)]:w-[min(18rem,85vw)]");
  });

  it("write `border: 0` followed by one side as three properties, never two competing shorthands", () => {
    // Tailwind sorts arbitrary properties by class name: `[border-bottom:…]` would come out before
    // `[border:0]` and be reset by it. `border-0` would leave the style `solid` where `border: 0` set `none`.
    const { getByRole } = render(<Tabs defaultValue="a"><TabsList><TabsTrigger value="a">a</TabsTrigger></TabsList></Tabs>);
    const classes = getByRole("tab").className.split(" ");
    expect(classes).toEqual(expect.arrayContaining(["[border-width:0_0_2px]", "[border-style:none_none_solid]", "[border-color:currentcolor_currentcolor_transparent]", "data-[state=active]:border-b-accent"]));
    expect(classes.filter((c) => /^\[border(-bottom)?:/.test(c) || c === "border-0")).toEqual([]);
  });

  it("let a caller's border colour replace the toast's on every side, its accent edge included, as the cascade did", () => {
    const { getAllByRole } = render(<><Toast title="t" variant="success" className="border-edge-control" /><Toast title="u" /></>);
    const [custom, plain] = getAllByRole("status").map((el) => el.className.split(" "));
    expect(custom).toEqual(expect.arrayContaining(["border", "border-l-[3px]", "border-edge-control", "data-[variant=success]:border-l-success"]));
    expect(custom).not.toContain("border-edge");
    expect(custom).not.toContain("border-l-accent"); // `.ob-toast { border-left: … }` lost to the caller's border colour
    expect(plain).toEqual(expect.arrayContaining(["border", "border-edge", "border-l-[3px]", "border-l-accent"]));
  });

  it("keep the resizable's steps over a caller's width, as their (0,3,0) rules won, each step written whole", () => {
    const { getByRole } = render(<Resizable label="r" axis="horizontal" className="w-[30rem]">r</Resizable>);
    const classes = getByRole("region").className.split(" ");
    expect(classes).toContain("w-[30rem]");
    for (let step = 0; step <= 12; step++) {
      const width = step === 0 ? "w-[20rem]" : `w-[calc(20rem+${step}rem)]`;
      const height = step === 0 ? "h-[12rem]" : `h-[calc(12rem+${step}rem)]`;
      expect(classes).toContain(`[&:is([data-axis=horizontal],[data-axis=both])]:data-[size=${step}]:${width}`);
      expect(classes).toContain(`[&:is([data-axis=vertical],[data-axis=both])]:data-[size=${step}]:${height}`);
    }
  });

  it("give every part the rules reach from outside its data-slot in the sources, and no source a converted class", async () => {
    // A dashboard page, a screen choice and a hint's code reach the hint by `[data-slot="hint"]`; a
    // commands card, a session history and a reference panel reach the pager, the section heading and
    // the empty state by attribute (styles.css, primitives.css). A data table's cells, a filter bar's
    // field, the saved views' select and a detail list's terms are reached through their part's slot
    // (primitives.css). A part rendered with its class alone would lose them.
    type Fs = { readFileSync(p: string, e: "utf8"): string; readdirSync(p: string, o: { recursive: true }): string[] };
    const fsModule = "node:fs";
    const fs = (await import(/* @vite-ignore */ fsModule)) as Fs;
    // Every package a screen is built from: the screen view (packages/screen) kept two classes of
    // family 7 that no rule drew any more, unseen, while it was left out of this list.
    const roots = [`${cwd}/src`, `${cwd}/../user-portal/src`, `${cwd}/../packages/ui/src`, `${cwd}/../packages/screen/src`, `${cwd}/../packages/auth-ui/src`];
    // The class modules (`*-classes.ts`) too: a variant there can still name a converted class
    // (`[&_.reference-pill]:` in sessions-classes.ts, found by the family-25 bench).
    const sources = roots.flatMap((root) => fs.readdirSync(root, { recursive: true })
      .filter((f) => /\.tsx?$/.test(f) && !f.endsWith(".d.ts") && !f.includes(".test.")).map((f) => [`${root}/${f}`, fs.readFileSync(`${root}/${f}`, "utf8")] as const));
    expect(sources.length).toBeGreaterThan(100);
    const slotted = [["hintClass", "hint"], ["emptyStateClass", "empty-state"], ["pagerClass", "pager"], ["sectionHeadingClass", "section-heading"],
      ["dataTableClass", "data-table"], ["filterBarClass", "filter-bar"], ["savedViewsClass", "saved-views"], ["detailListClass", "detail-list"]] as const;
    const unslotted: string[] = [];
    const converted: string[] = [];
    const formless: string[] = [];
    for (const [file, text] of sources) {
      // The slot and Form checks read JSX tags: a class module has none.
      const jsx = file.endsWith(".tsx");
      for (const [name, slot] of jsx ? slotted : []) {
        // @openbastion/auth-ui names its own hint class `hintClass` (parts.tsx): not this one.
        if (new RegExp(`(const ${name}\\b|import \\{[^}]*\\b${name}\\b[^}]*\\} from "\\./)`).test(text)) continue;
        for (const m of text.matchAll(new RegExp(`\\b${name}\\b`, "g"))) {
          const tag = text.slice(text.lastIndexOf("<", m.index), m.index);
          if (/^<[a-z]/.test(tag) && !tag.includes(`data-slot="${slot}"`)) unslotted.push(`${file}:${text.slice(0, m.index).split("\n").length}`);
        }
      }
      if (/["'` ]ob-(page|page-header|page-subtitle|hint|form-actions|visually-hidden|gated-action|surface|form-card|form-fields|pager|panel|stat-(grid|card|label|value|total|detail|unavailable|link)|empty-state|note|section-heading|table-wrap|data-table|table-actions|filter-(bar|grid|help|count)|saved-views|saved-view-form|detail-list)["'` ]/.test(text)) converted.push(file);
      // Application classes of styles.css written in utilities (families 11 to 13): no rule draws them any more.
      if (/["'` ](request-kind|security-(findings|finding-title|limitations)|preferences-(backdrop|dialog|dialog-head|close|fields|checkbox|storage-error)|shortcut-help)["'` ]/.test(text)) converted.push(file);
      // The command palette and its trigger (family 14); its ids and the Command's data-slot are not classes.
      if (/(?<!(\bid|aria-controls|data-slot)=)["'` ](command-(trigger|palette|palette-backdrop|palette-results|palette-footer|option|enter|empty|close)|visually-hidden|account-inventory)["'` ]/.test(text)) converted.push(file);
      // The shell's header (family 15); `app-header-actions` is a data-slot, not a class.
      if (/(?<!(\bid|aria-controls|data-slot)=)["'` ](app-header|header-actions|topbar-breadcrumb|icon-button|header-help-link|mobile-menu-toggle|environment-badge|workspace-environment-mark|notifications-(menu|panel|panel-heading|empty))["'` ]/.test(text)) converted.push(file);
      // The sidebar's brand, navigation and footer (family 16); their data-slots are not classes.
      if (/(?<!(\bid|aria-controls|data-slot)=)["'` ](brand-mark|sidebar-(brand|brand-copy|collapse-toggle|resource-link|footer|footer-heading|status-dot)|nav-(group|group-title|item|item-label|entry|favorite-toggle|resources))["'` ]/.test(text)) converted.push(file);
      // The workspace selector and the operator menu (family 17); `workspace-menu` is also an id, and their data-slots are not classes.
      if (/(?<!(\bid|aria-controls|data-slot)=)["'` ](avatar|(sidebar-)?user-menu(-(trigger|panel|identity|chevron|summary|section|item|signout))?|sidebar-workspace-(selector|label|card|copy)|workspace-(menu|menu-caption|menu-current|selector-chevron))["'` ]/.test(text)) converted.push(file);
      // The shell's layout (family 18): the workspace grid, the sidebar's frame, the content column and the main landmark; their data-slots are not classes.
      if (/(?<!(\bid|aria-controls|data-slot)=)["'` ]app-(workspace|sidebar|content|main)["'` ]/.test(text)) converted.push(file);
      // The rest of the shell (family 19): the skip link, the phone navigation's backdrop, the legal footer and the language switcher; their data-slots and data-* attributes are not classes.
      if (/(?<!(\bid|aria-controls|data-slot)=)["'` ](skip-link|navigation-backdrop|legal-notice|language-switcher(-label)?)["'` ]/.test(text)) converted.push(file);
      // The dashboard (family 20): no class of its own any more; its panels' ids, the labels that point at
      // them and the metrics' data-slot are not classes.
      if (/(?<!(\bid|aria-labelledby|data-slot)=)["'` ]dashboard-[a-z-]+["'` ]/.test(text)) converted.push(file);
      // The live sessions workspace (family 21): its headings' ids, the regions that point at them and the
      // workspace's and the queue's data-slot are not classes.
      if (/(?<!(\bid|aria-labelledby|data-slot)=)["'` ](sessions-live-[a-z-]+|session-tabs|session-alert-tab-badge)["'` ]/.test(text)) converted.push(file);
      // The history, recordings and alerts tabs (family 22): no class of their own.
      if (/(?<!(\bid|aria-labelledby)=)["'` ](session-(history|recordings|alerts|toolbar-date|history-toolbar|alerts-toolbar|alerts-table)|session-recordings-(layout|list|rows)|session-recording-(row|row-id|row-meta|preview|preview-heading|preview-commands|preview-footer|footer|truncated|search|replay))["'` ]/.test(text)) converted.push(file);
      // The reference indicators, tabs and pagination line (family 23): utilities of shared/ui/reference-classes.ts;
      // the indicator grid's and card's data-slot are not classes.
      if (/(?<!data-slot=)["'` ](reference-(metrics|metric|metric--[a-z]+|metric-(label|value|detail)|tabs|tab-count|table-footer|table-range|pager|pager-gap))["'` ]/.test(text)) converted.push(file);
      // The reference tables, cells, pills, links and row actions (family 25): utilities of shared/ui/reference-classes.ts.
      // A descendant variant that names one of them (`[&_.reference-pill]:`) reaches it by its class too.
      if (/(["'` ]|_\.)(reference-(table-wrap|table|identifier|address|cell-note|cell-muted|cell-warning|pill|link|open-cell|row-actions))(["'` ]|\])/.test(text)) converted.push(file);
      // The reference panels, their heading and badge, the unavailable panel, the requests section and the
      // approval cards (family 26): utilities of shared/ui/reference-classes.ts.
      if (/(["'` ]|_\.)(reference-(panel|panel-heading|panel-badge|unavailable|section|section-heading)|approval-(cards|card|card-time|card-account|card-reason))(["'` ]|\])/.test(text)) converted.push(file);
      // The reference cards, rows, state pills, facts and the chrome link (family 27): utilities of
      // shared/ui/reference-classes.ts, one class per tone and layout. A class once built from a prefix
      // (`reference-card--${tone}`) is caught by its prefix.
      if (/(["'` ]|_\.)(reference-(card(--[a-z]*|-head|-heading|-subtitle|-rows|-foot)?|row(-mark|-copy|-title|-description)?|state(--[a-z]*)?|facts(--stacked|-action)?|fact|link--chrome))(["'` ]|\]|\$)/.test(text)) converted.push(file);
      // The settings layout, declared fields, notes, the Général rules and the switch (family 28): utilities of
      // pages/settings/settings-classes.ts and shared/ui/reference-classes.ts. The promo paragraph's data-slot is not a class.
      if (/(?<!data-slot=)(["'` ]|_\.)(settings-(tabs|layout|column|fields(--single)?|field|inline-note|inline-fact|footnote|promo-body|toggle|toggle-copy|facts-inline)|reference-switch(-knob)?)(["'` ]|\]|\$)/.test(text)) converted.push(file);
      // The mockup's tables (family 29): utilities of shared/ui/reference-classes.ts (referenceMockTableClass).
      if (/(["'` ]|_\.)(account-table|session-history-table|audit-journal-table)(["'` ]|\]|\$)/.test(text)) converted.push(file);
      // The mockup's simulated elements and the route's error state (family 30): utilities of
      // pages/mockup/mockup-classes.ts and app/shell-classes.ts; their headings' and fields' ids are not classes.
      if (/(?<!(\bid|aria-labelledby|htmlFor)=)(["'` ]|_\.)(simulated-(panel(-heading|-note|-actions)?|badge|muted|origin|sessions-table|event(-list|-top|-details)?|drawer(-facts)?|stream|activity|dialog-actions)|route-error)(["'` ]|\]|\$)/.test(text)) converted.push(file);
      // The audit screen's panels, recommendations card and link, and the journal's unavailable row (family 31):
      // utilities of pages/audit/audit-classes.ts; the hooks without a rule (`audit-tabs`, `audit-journal`) are
      // gone with them, and the panels' heading ids are not classes.
      if (/(?<!(\bid|aria-labelledby)=)(["'` ]|_\.)(audit-(panels|coverage(-grid|-item|-label|-value|-track|-detail)?|panel-(note|footnote)|recommendations(-heading|-badge|-state|-link)?|recommendation|journal(-state)?|tabs))(["'` ]|\]|\$)/.test(text)) converted.push(file);
      // The Infrastructure screen (family 32): utilities of pages/infrastructure/infrastructure-classes.ts; a value
      // the API cannot give carries `data-unavailable`, not a class.
      if (/(["'` ]|_\.)(infrastructure-(metrics|panels|connectors|table(-empty)?)|topology-(flow|node(--bastion|--target)?|targets|link|branch)|cluster-health(-row|-head|-track|-latency)?|is-unavailable)(["'` ]|\]|\$)/.test(text)) converted.push(file);
      // The dialogs of section 19 (family 33): the new-access request and the screen choice are utilities of
      // pages/sessions/sessions-classes.ts, the account dialogs' forms of pages/accounts/account-dialog-classes.ts;
      // the hooks without a rule (`screen-profile-dialog`, `browser-sftp-policy-dialog`, `ssh-tunnel-policy-dialog`)
      // are gone with them. Ids that start with these names (`screen-choice-hint-…`) are not classes.
      if (/(["'` ]|_\.)(request-access-dialog|screen-profile-(dialog|form)|screen-choice|browser-sftp-policy-dialog|ssh-tunnel-policy-dialog)(["'` ]|\]|\$)/.test(text)) converted.push(file);
      // The workspace of the remote screens (family 35): utilities of the User Portal's app/screen-workspace-classes.ts.
      // The panel keeps `screen-workspace-panel`, without a rule, for the browser test that selects it.
      if (/(["'` ]|_\.)(screen-workspace(-(header|tabs|tab|count|notice|toast|note|recorded))?)(["'` ]|\]|\$)/.test(text)) converted.push(file);
      // The floating controls over the remote screen and the fallback toolbar (family 37): utilities of
      // @openbastion/ui's lib/remote-screen-classes.ts; the pin is told apart by `data-hud="pin"`, and the
      // folded state stays the `is-collapsed` class the screen toggles.
      if (/(["'` ]|_\.)(screen-hud(-(main|panel|confirm|identity|remaining|recorded|metrics|pin))?|screen-toolbar-fallback)(["'` ]|\]|\$)/.test(text)) converted.push(file);
      // The replay's event markers and controls (family 38): utilities of pages/audit/replay-classes.ts. The
      // clipboard keeps `screen-clipboard` and `screen-clipboard-history`, without a rule, for the browser tests.
      if (/(["'` ]|_\.)(screen-events(-list|-note)?|replay-controls)(["'` ]|\]|\$)/.test(text)) converted.push(file);
      // The screen's own size (family 39): utilities of @openbastion/ui's lib/remote-screen-classes.ts, composed by
      // cn. The screen, its canvas and the canvas's `pointer-drawn` state keep their names, without a rule.
      if (/(["'` ]|_\.)(screen-display-actual|screen-canvas-actual)(["'` ]|\]|\$)/.test(text)) converted.push(file);
      // The reference filter bar (family 24): utilities of shared/ui/reference-classes.ts.
      if (/["'` ](reference-(table-toolbar|search|select|toolbar-action))["'` ]/.test(text)) converted.push(file);
      // The builder's id (`account-filter-builder`, its trigger's aria-controls) is not a class.
      if (/(?<!(\bid|aria-controls)=)["'` ]account-filter-(bar|trigger|trigger-icon|chevron|count|toolbar-actions|scope|builder|rules|rule|join-control|join-placeholder|field|operator|value|remove|actions|builder-footer)["'` ]/.test(text)) converted.push(file);
      // The saved view form is a Form: the form's display and gap won over the rule's, and stay after its class.
      for (const m of jsx ? text.matchAll(/\bsavedViewFormClass\b/g) : []) {
        const line = text.slice(text.lastIndexOf("\n", m.index) + 1, m.index);
        if (!line.startsWith("import") && !text.startsWith("savedViewFormClass} grid gap-4`", m.index)) formless.push(`${file}:${text.slice(0, m.index).split("\n").length}`);
      }
    }
    expect(unslotted).toEqual([]);
    expect(converted).toEqual([]);
    expect(formless).toEqual([]);
  });

  it("draw the border of the surface, the stat card, the empty state, the note, the pager, the filter bar and the detail list in CanvasText in forced colors, as the block they leave did", () => {
    for (const c of [surfaceClass, statCardClass, emptyStateClass, noteClass, pagerClass, filterBarClass, detailListClass]) expect(c.split(" ")).toContain("forced-colors:border-[color:CanvasText]");
  });

  it("keep a Form's own gap after the card's and the fields' classes, as the Form's utility won over those rules", () => {
    const { container } = render(<FormCard label="f" submitLabel="s" onSubmit={() => {}}>c</FormCard>);
    const form = container.querySelector("form")!;
    expect(form.classList.contains("gap-4")).toBe(true);
    expect(form.classList.contains("gap-[0.85rem]")).toBe(false);
    expect(cn("grid gap-4 min-w-0", `${formFieldsClass} gap-4`).split(" ")).toContain("gap-4");
  });

  it("span a wide field over the row of the fields from the fields' own class, at the (0,2,0) of the rule it replaces, so a Form carries it too", async () => {
    const css = (await postcss([tailwind()]).process(`@import "./tailwind.css";\n@source not "../..";\n@source inline(${JSON.stringify(formFieldsClass)});\n`, { from: entry })).css;
    expect(css).toMatch(/\.\\\[\\&_\\\.wide\\\]\\:col-\\\[1\\\/-1\\\] \.wide \{\s*grid-column: 1\/-1;/);
  });

  it("reach the saved view form's label, field and buttons from its own class, at the specificity of the rules it replaces, as it is a Form", async () => {
    const css = (await postcss([tailwind()]).process(`@import "./tailwind.css";\n@source not "../..";\n@source inline(${JSON.stringify(savedViewFormClass)});\n`, { from: entry })).css;
    expect(css).toMatch(/\.\\\[\\&_label\\\]\\:flex-1 label \{\s*flex: 1;/);
    expect(css).toMatch(/\.\\\[\\&_input\\\]\\:min-w-0 input \{\s*min-width: 0/);
    expect(css).toContain(String.raw`.\[\&\>\[data-slot\=button\]\]\:min-h-\[2\.5rem\] > [data-slot=button] {`);
    const merged = cn("grid gap-4 min-w-0", `${savedViewFormClass} grid gap-4`).split(" ");
    expect(merged).toEqual(expect.arrayContaining(["grid", "gap-4", "[align-items:end]"]));
    expect(merged).not.toContain("flex");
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
