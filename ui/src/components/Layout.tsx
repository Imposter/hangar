// SPDX-License-Identifier: MIT
//
// The shell, after Gatehouse's console: a sidebar (brand, products, admin pages, the
// signed-in user), a top bar with breadcrumbs, and at phone width the sidebar in a drawer
// (shadcn's Sheet). The sidebar is a full-height column; its contents stick to the viewport.
import { Fragment, useEffect, useRef, useState } from "react";
import {
  Link,
  NavLink,
  Outlet,
  useLocation,
  useParams,
} from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import {
  BookOpen,
  Boxes,
  Layers,
  LogOut,
  Menu,
  Package,
  Radar,
  ScrollText,
  Settings,
  X,
  type LucideIcon,
} from "lucide-react";
import { api, setCsrfToken } from "../api/client";
import { useProducts } from "../api/queries";
import { useMe } from "../auth/session";
import { can, topRole } from "../auth/roles";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "@/components/ui/breadcrumb";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetTitle,
} from "@/components/ui/sheet";
import { cn } from "@/lib/cn";
import { Avatar, BrandMark, IconButton } from "./kit";

const phoneQuery = "(width < 48rem)";

export function Layout() {
  const [drawer, setDrawer] = useState(false);
  const main = useRef<HTMLElement>(null);
  const loc = useLocation();
  useEffect(() => {
    const mq = window.matchMedia?.(phoneQuery);
    if (!mq) return;
    const on = () => !mq.matches && setDrawer(false);
    mq.addEventListener?.("change", on);
    return () => mq.removeEventListener?.("change", on);
  }, []);
  // A navigation closes the drawer and starts the new page at the top.
  const first = useRef(true);
  useEffect(() => {
    if (first.current) {
      first.current = false;
      return;
    }
    setDrawer(false);
    window.scrollTo?.(0, 0);
  }, [loc.pathname]);
  return (
    <div className="flex min-h-svh bg-background text-sm text-foreground">
      <a
        href="#main"
        className="fixed start-3 top-3 z-[100] -translate-y-[200%] rounded-md border border-primary bg-card px-4 py-2 font-semibold text-primary focus:translate-y-0 focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none"
        onClick={(e) => {
          e.preventDefault();
          main.current?.focus();
        }}
      >
        Skip to content
      </a>
      <aside className="hidden w-62 shrink-0 border-e bg-card md:block">
        <div className="sticky top-0 flex h-svh flex-col overflow-y-auto">
          <SidebarContent />
        </div>
      </aside>
      <Sheet open={drawer} onOpenChange={setDrawer}>
        <SheetContent
          id="hg-sidebar"
          side="left"
          showCloseButton={false}
          className="w-[min(18rem,85vw)] gap-0 overflow-y-auto bg-card p-0 sm:max-w-none"
        >
          <SheetTitle className="sr-only">Navigation</SheetTitle>
          <SheetDescription className="sr-only">Hangar</SheetDescription>
          <SidebarContent onClose={() => setDrawer(false)} />
        </SheetContent>
      </Sheet>
      <div className="flex min-w-0 flex-1 flex-col">
        <Topbar onMenu={() => setDrawer(true)} drawerOpen={drawer} />
        <main
          ref={main}
          id="main"
          tabIndex={-1}
          className="flex w-full max-w-[77.5rem] flex-col gap-6 px-7 pt-7 pb-14 outline-none max-md:gap-4 max-md:px-4 max-md:pt-4.5 max-md:pb-12"
        >
          <Outlet />
        </main>
      </div>
    </div>
  );
}

function Brand({ compact }: { compact?: boolean }) {
  return (
    <Link
      to="/"
      className="flex min-w-0 items-center gap-2.5 rounded-md p-1 text-foreground no-underline outline-none hover:no-underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
    >
      <BrandMark className={compact ? "size-7" : "size-8"} />
      <span className="flex min-w-0 flex-col leading-tight">
        <span className="truncate font-brand text-[1.0625rem] font-semibold tracking-[0.01em]">
          Hangar
        </span>
        {!compact && (
          <span className="truncate text-xs font-normal text-muted-foreground">
            Update server
          </span>
        )}
      </span>
    </Link>
  );
}

const itemClass = (current: boolean, nested?: boolean) =>
  cn(
    "flex h-9 items-center gap-2.5 rounded-md px-2.5 font-medium text-soft-foreground no-underline transition-colors outline-none hover:bg-muted hover:text-foreground hover:no-underline focus-visible:ring-[3px] focus-visible:ring-ring/50",
    nested && "h-8 ps-8 text-[0.8125rem]",
    current &&
      "bg-bg-accent font-semibold text-primary hover:bg-bg-accent hover:text-primary",
  );

function Item({
  to,
  icon: I,
  label,
  end,
  nested,
  count,
  also,
}: {
  to: string;
  icon: LucideIcon;
  label: string;
  end?: boolean;
  nested?: boolean;
  count?: number;
  /** Also current under this path (a release page is under Releases). */
  also?: string;
}) {
  const { pathname } = useLocation();
  const extra = !!also && pathname.startsWith(also);
  return (
    <NavLink
      to={to}
      end={end}
      className={({ isActive }) => itemClass(isActive || extra, nested)}
      aria-current={extra ? "page" : undefined}
    >
      {({ isActive: hit }) => {
        const isActive = hit || extra;
        return (
          <>
            <I
              className={cn(
                "size-4 shrink-0",
                isActive ? "text-primary" : "text-muted-foreground",
              )}
              aria-hidden="true"
            />
            <span className="min-w-0 flex-1 truncate">{label}</span>
            {count !== undefined && (
              <span
                className={cn(
                  "text-xs font-medium tabular-nums",
                  isActive ? "text-primary" : "text-muted-foreground",
                )}
              >
                {count}
              </span>
            )}
          </>
        );
      }}
    </NavLink>
  );
}

function GroupLabel({ id, children }: { id: string; children: string }) {
  return (
    <p
      id={id}
      className="m-0 mb-1 px-2.5 text-[0.6875rem] font-semibold tracking-[0.06em] text-muted-foreground uppercase"
    >
      {children}
    </p>
  );
}

function SidebarContent({ onClose }: { onClose?: () => void }) {
  const me = useMe();
  const qc = useQueryClient();
  const products = useProducts();
  const { product: current } = useParams();
  const [leaving, setLeaving] = useState(false);
  const who = me.name || me.email || me.sub;
  const role = topRole(me);
  const suffix = onClose ? "-d" : "";

  async function signOut() {
    setLeaving(true);
    const next = await api.logout();
    setCsrfToken("");
    qc.clear();
    window.location.assign(next ?? "/sign-in");
  }

  return (
    <div className="flex min-h-full flex-1 flex-col gap-5 px-3 py-4">
      <div className="flex items-center gap-2">
        <div className="min-w-0 flex-1">
          <Brand />
        </div>
        {onClose && (
          <IconButton icon={X} label="Close navigation" onClick={onClose} />
        )}
      </div>
      <nav className="flex flex-1 flex-col gap-4" aria-label="Main">
        <div className="flex flex-col gap-px">
          <Item
            to="/"
            end
            icon={Boxes}
            label="Products"
            count={products.data?.length}
          />
        </div>
        {!!products.data?.length && (
          <div
            className="flex flex-col gap-px"
            role="group"
            aria-labelledby={`nav-products${suffix}`}
          >
            <GroupLabel id={`nav-products${suffix}`}>Your products</GroupLabel>
            {products.data.map((p) => {
              const base = `/p/${encodeURIComponent(p.slug)}`;
              const open = p.slug === current;
              return (
                <Fragment key={p.slug}>
                  {open ? (
                    <Link
                      to={base}
                      className={cn(
                        itemClass(false),
                        "font-semibold text-foreground",
                      )}
                      aria-current="location"
                    >
                      <Package
                        className="size-4 shrink-0 text-primary"
                        aria-hidden="true"
                      />
                      <span className="min-w-0 flex-1 truncate">
                        {p.name || p.slug}
                      </span>
                    </Link>
                  ) : (
                    <Item to={base} icon={Package} label={p.name || p.slug} />
                  )}
                  {open && (
                    <>
                      <Item
                        to={base}
                        end
                        nested
                        icon={Layers}
                        label="Releases"
                        also={`${base}/releases/`}
                      />
                      <Item
                        to={`${base}/installs`}
                        nested
                        icon={Radar}
                        label="Installs"
                      />
                    </>
                  )}
                </Fragment>
              );
            })}
          </div>
        )}
        {can.admin(me) && (
          <div
            className="flex flex-col gap-px"
            role="group"
            aria-labelledby={`nav-admin${suffix}`}
          >
            <GroupLabel id={`nav-admin${suffix}`}>Administration</GroupLabel>
            <Item to="/admin/audit" icon={ScrollText} label="Audit log" />
            <Item to="/admin/settings" icon={Settings} label="Settings" />
          </div>
        )}
      </nav>
      <div className="flex flex-col gap-1 border-t pt-2.5">
        <div className="flex items-center gap-2.5 px-1">
          <Avatar name={who} size="s" />
          <span className="flex min-w-0 flex-1 flex-col leading-tight">
            <span
              className="truncate text-[0.8125rem] font-semibold"
              title={me.email || who}
            >
              {who}
            </span>
            <span className="text-xs text-muted-foreground">
              {role ? role[0]!.toUpperCase() + role.slice(1) : "No role"}
            </span>
          </span>
          <IconButton
            icon={LogOut}
            label="Sign out"
            onClick={signOut}
            disabled={leaving}
          />
        </div>
      </div>
    </div>
  );
}

interface Crumb {
  label: string;
  to?: string;
  mono?: boolean;
}

/** Breadcrumbs from the route: Products › product › page. */
function useCrumbs(): Crumb[] {
  const { pathname } = useLocation();
  const { product, version, id } = useParams();
  const products = useProducts();
  const name = products.data?.find((p) => p.slug === product)?.name || product;
  const base = product ? `/p/${encodeURIComponent(product)}` : "";
  if (pathname.startsWith("/admin/audit"))
    return [{ label: "Administration" }, { label: "Audit log" }];
  if (pathname.startsWith("/admin/settings"))
    return [{ label: "Administration" }, { label: "Settings" }];
  const out: Crumb[] = [{ label: "Products", to: "/" }];
  if (!product)
    return out.length === 1 && pathname === "/"
      ? [{ label: "Products" }]
      : [...out, { label: "Not found" }];
  out.push({ label: name ?? product, to: base });
  if (pathname.includes("/installs")) {
    out.push({ label: "Installs", to: `${base}/installs` });
    if (id) out.push({ label: id, mono: true });
  } else if (pathname.endsWith("/releases/new"))
    out.push({ label: "New release" });
  else if (version) {
    out.push({
      label: version,
      to: `${base}/releases/${encodeURIComponent(version)}`,
      mono: true,
    });
    if (pathname.endsWith("/edit")) out.push({ label: "Edit" });
  }
  return out;
}

function Topbar({
  onMenu,
  drawerOpen,
}: {
  onMenu: () => void;
  drawerOpen: boolean;
}) {
  const crumbs = useCrumbs();
  return (
    <header className="sticky top-0 z-20 flex min-h-14 items-center gap-4 border-b bg-card px-7 py-2 max-md:gap-2.5 max-md:px-3">
      <IconButton
        outline
        icon={Menu}
        className="md:hidden"
        label="Open navigation"
        aria-expanded={drawerOpen}
        aria-controls={drawerOpen ? "hg-sidebar" : undefined}
        onClick={onMenu}
      />
      <span className="min-w-0 md:hidden">
        <Brand compact />
      </span>
      <Breadcrumb aria-label="Breadcrumb" className="min-w-0 max-md:hidden">
        <BreadcrumbList className="flex-nowrap text-muted-foreground">
          {crumbs.map((c, i) => {
            const last = i === crumbs.length - 1;
            return (
              <Fragment key={i}>
                {i > 0 && (
                  <BreadcrumbSeparator className="text-border-strong" />
                )}
                <BreadcrumbItem className="min-w-0">
                  {!last && c.to ? (
                    <BreadcrumbLink
                      asChild
                      className="font-normal whitespace-nowrap text-muted-foreground no-underline hover:text-foreground"
                    >
                      <Link
                        to={c.to}
                        className={cn(c.mono && "font-mono text-[0.8125rem]")}
                      >
                        {c.label}
                      </Link>
                    </BreadcrumbLink>
                  ) : (
                    <BreadcrumbPage
                      className={cn(
                        "max-w-96 truncate",
                        last
                          ? "font-semibold text-foreground"
                          : "text-muted-foreground",
                        c.mono && "font-mono text-[0.8125rem]",
                      )}
                    >
                      {c.label}
                    </BreadcrumbPage>
                  )}
                </BreadcrumbItem>
              </Fragment>
            );
          })}
        </BreadcrumbList>
      </Breadcrumb>
      <span className="min-w-0 flex-1" />
      <a
        className="inline-flex items-center gap-1.5 rounded-sm text-[0.8125rem] font-medium whitespace-nowrap text-soft-foreground no-underline outline-none hover:text-foreground hover:no-underline focus-visible:ring-[3px] focus-visible:ring-ring/50 max-md:hidden"
        href="https://github.com/Imposter/hangar/blob/main/docs/spec.md"
        target="_blank"
        rel="noreferrer"
      >
        <BookOpen className="size-4" aria-hidden="true" />
        Docs
      </a>
    </header>
  );
}
