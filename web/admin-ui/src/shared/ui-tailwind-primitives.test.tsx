import { describe, expect, it } from "vitest";
import { render } from "@testing-library/react";
import postcss from "postcss";
import tailwind from "@tailwindcss/postcss";
import {
  Alert, AppLoadingState, AspectRatio, Avatar, Badge, Button, Card, Checkbox, Form, FormDescription, FormField, Image, Input,
  InputOTP, Label, Progress, RadioGroup, RadioGroupItem, ScrollArea, Select, Separator, Skeleton, Slider, Switch, Textarea,
  Toggle, ToggleGroup, ToggleGroupItem, cn, noticeClass,
} from "@openbastion/ui";

// ADR-0166, ADR-0167: the form, feedback and surface primitives of @openbastion/ui are written in Tailwind utilities on the token
// theme. Two guarantees the rendering bench cannot give on its own: every class they render is a
// utility Tailwind produces (a typo would silently draw nothing), and `cn` arbitrates a caller's
// utilities against the primitive's the way the cascade used to.
const cwd = (globalThis as unknown as { process: { cwd(): string } }).process.cwd();
const entry = `${cwd}/src/app/tailwind-probe.css`;

// CSS.escape for class names (jsdom has none): every character outside [A-Za-z0-9_-] is escaped.
const selectorOf = (name: string) => "." + name.replace(/[^A-Za-z0-9_-]/g, (c) => `\\${c}`);

function renderedClasses(): string[] {
  const { container } = render(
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
  container.querySelectorAll("[class]").forEach((el) => el.classList.forEach((c) => names.add(c)));
  return [...names];
}

describe("form, feedback and surface primitives in Tailwind utilities (ADR-0166, ADR-0167)", () => {
  it("render no .ob-* class, and each control carries its data-slot", () => {
    const names = renderedClasses();
    expect(names.filter((c) => c.startsWith("ob-"))).toEqual([]);
    for (const slot of ["button", "input", "textarea", "label", "checkbox", "select", "form", "form-field", "radio-group", "toggle-group", "alert", "badge",
      "card", "separator", "skeleton", "aspect-ratio", "avatar", "scroll-area", "image", "image-placeholder", "progress"]) {
      expect(document.querySelector(`[data-slot="${slot}"]`), slot).not.toBeNull();
    }
  });

  it("render only classes the token theme compiles", async () => {
    const names = renderedClasses();
    expect(names.length).toBeGreaterThan(100);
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

  it("keep the line height when a caller sets only the size: the tokens' text-* has none", () => {
    expect(cn("leading-[1.25] text-[0.88rem]", "text-sm")).toBe("leading-[1.25] text-sm");
  });

  it("know the token theme's own names", () => {
    expect(cn("text-fg", "text-mfa-heading")).toBe("text-fg text-mfa-heading"); // a size, not a colour
    expect(cn("min-h-[2.5rem]", "min-h-mfa-submit-height")).toBe("min-h-mfa-submit-height");
    expect(cn("rounded-sm", "rounded-login-control")).toBe("rounded-login-control");
  });
});
