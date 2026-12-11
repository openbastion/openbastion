export type AppSidebarFooterProps = {
  title: string;
  detail: string;
};

// The footer's classes (ADR-0167, family 16): its third pass (section 15) made it a raised card; the
// earlier ones only left their colour and font size. Collapsed, only the dot remains.
const sidebarFooterClass = [
  "grid items-center gap-[0.35rem] mt-auto py-[0.85rem] px-[0.65rem] text-chrome-muted text-[0.72rem] bg-chrome-raised",
  "border border-chrome-edge rounded-[0.6rem] [@media(min-width:761px)]:[.sidebar-collapsed_&]:justify-center",
  "[&_p]:ps-[0.9rem] [.sidebar-collapsed_&_p]:hidden",
].join(" ");
const sidebarStatusDotClass = "w-[0.45rem] h-[0.45rem] [flex:0_0_auto] bg-chrome-accent rounded-[50%]";

// The state of the console, at the bottom of the sidebar. It states a fact, not a destination.
export function AppSidebarFooter({ title, detail }: AppSidebarFooterProps) {
  return (
    <div className={sidebarFooterClass}>
      <div className="[.sidebar-collapsed_&_strong]:hidden">
        <span className={sidebarStatusDotClass} aria-hidden="true" />
        <strong>{title}</strong>
      </div>
      <p>{detail}</p>
    </div>
  );
}
