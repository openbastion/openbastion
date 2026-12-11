// The OpenBastion shield, shared by the sidebar, the header and the login card so the three stay
// identical. Decorative: the brand name is always spelled out next to it.
// Its classes (ADR-0167, family 16): the accent tile `.brand-mark` drew. In the sidebar's brand
// block it becomes the dark chrome tile, a variant of that block (`AppSidebarBrand`).
export const brandMarkClass = "grid place-items-center w-[2.25rem] h-[2.25rem] rounded-md text-on-accent bg-accent [box-shadow:none] [&_svg]:w-[18px] [&_svg]:h-[18px]";

export function AppBrandMark({ className = brandMarkClass }: { className?: string }) {
  return (
    <span className={className} aria-hidden="true">
      <svg
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.9"
        strokeLinecap="round"
        strokeLinejoin="round"
      >
        <path d="M12 3 4.5 6v5.4c0 4.4 3.1 8.2 7.5 9.6 4.4-1.4 7.5-5.2 7.5-9.6V6L12 3Z" />
        <path d="m9.4 12.2 1.9 1.9 3.5-3.8" />
      </svg>
    </span>
  );
}
