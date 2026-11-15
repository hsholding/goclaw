import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Pencil, Search, Users } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { EmptyState } from "@/components/shared/empty-state";
import { formatDate } from "@/lib/format";
import type { ChannelContact } from "@/types/contact";
import { personAttr, type TenantUserData } from "@/types/tenant";

interface PeopleTableProps {
  people: TenantUserData[];
  /** Contacts linked to a person; grouped here by the person they belong to. */
  linkedContacts: ChannelContact[];
  onEditPerson: (person: TenantUserData) => void;
}

type TierFilter = "all" | "internal" | "external" | "unlinked";

interface PersonRow {
  person: TenantUserData;
  external: string;
  level: string;
  title: string;
  department: string;
  accounts: ChannelContact[];
  lastSeen: string;
}

const TH = "px-3 py-2.5 text-left font-medium text-xs uppercase tracking-wide text-muted-foreground";

/**
 * One row per person rather than per account: who they are, which side of the
 * organisation they are on, their rank, and the accounts they reach the bot from.
 */
export function PeopleTable({ people, linkedContacts, onEditPerson }: PeopleTableProps) {
  const { t } = useTranslation("contacts");
  const [search, setSearch] = useState("");
  const [tier, setTier] = useState<TierFilter>("all");

  const rows = useMemo<PersonRow[]>(() => {
    const byPerson = new Map<string, ChannelContact[]>();
    for (const c of linkedContacts) {
      if (!c.merged_id || c.contact_type !== "user") continue;
      const list = byPerson.get(c.merged_id) ?? [];
      list.push(c);
      byPerson.set(c.merged_id, list);
    }
    return people
      .map((person) => {
        const accounts = byPerson.get(person.id) ?? [];
        const lastSeen = accounts.reduce((max, c) => (c.last_seen_at > max ? c.last_seen_at : max), "");
        return {
          person,
          external: personAttr(person, "external"),
          level: personAttr(person, "level"),
          title: personAttr(person, "title"),
          department: personAttr(person, "department"),
          accounts,
          lastSeen,
        };
      })
      .sort((a, b) => a.person.user_id.localeCompare(b.person.user_id, undefined, { numeric: true }));
  }, [people, linkedContacts]);

  const counts = useMemo(
    () => ({
      all: rows.length,
      internal: rows.filter((r) => !r.external).length,
      external: rows.filter((r) => r.external).length,
      unlinked: rows.filter((r) => r.accounts.length === 0).length,
    }),
    [rows],
  );

  const visible = useMemo(() => {
    const q = search.trim().toLowerCase();
    return rows.filter((r) => {
      if (tier === "internal" && r.external) return false;
      if (tier === "external" && !r.external) return false;
      if (tier === "unlinked" && r.accounts.length > 0) return false;
      if (!q) return true;
      return [r.person.user_id, r.person.display_name ?? "", r.title, r.department, r.level]
        .some((v) => v.toLowerCase().includes(q));
    });
  }, [rows, search, tier]);

  const tiers: TierFilter[] = ["all", "internal", "external", "unlinked"];

  return (
    <div>
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative min-w-[200px] max-w-md flex-1">
          <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder={t("people.searchPlaceholder")}
            className="pl-9"
          />
        </div>
        <div className="flex flex-wrap gap-1.5">
          {tiers.map((key) => (
            <button
              key={key}
              type="button"
              onClick={() => setTier(key)}
              aria-pressed={tier === key}
              className={`min-h-9 rounded-md border px-3 text-sm transition-colors ${
                tier === key ? "border-primary bg-primary/10 text-primary" : "text-muted-foreground hover:bg-muted/40"
              }`}
            >
              {t(`people.tiers.${key}`)} <span className="tabular-nums opacity-70">{counts[key]}</span>
            </button>
          ))}
        </div>
      </div>

      <div className="mt-3">
        {visible.length === 0 ? (
          <EmptyState
            icon={Users}
            title={rows.length === 0 ? t("people.emptyTitle") : t("noMatchTitle")}
            description={rows.length === 0 ? t("people.emptyDescription") : t("noMatchDescription")}
          />
        ) : (
          <div className="overflow-x-auto rounded-md border">
            <table className="w-full min-w-[900px] text-sm">
              <thead>
                <tr className="border-b bg-muted/50">
                  <th className={TH}>{t("people.columns.person")}</th>
                  <th className={TH}>{t("people.columns.tier")}</th>
                  <th className={TH}>{t("people.columns.level")}</th>
                  <th className={TH}>{t("people.columns.title")}</th>
                  <th className={TH}>{t("people.columns.department")}</th>
                  <th className={TH}>{t("people.columns.accounts")}</th>
                  <th className={TH}>{t("people.columns.lastSeen")}</th>
                  <th className="w-10 px-3 py-2.5" />
                </tr>
              </thead>
              <tbody>
                {visible.map((r) => (
                  <tr
                    key={r.person.id}
                    className="cursor-pointer border-b transition-colors last:border-0 hover:bg-muted/20"
                    onClick={() => onEditPerson(r.person)}
                  >
                    <td className="px-3 py-2.5">
                      <span className="block font-medium">{r.person.display_name || "—"}</span>
                      <span className="font-mono text-xs text-muted-foreground">{r.person.user_id}</span>
                    </td>
                    <td className="px-3 py-2.5">
                      <TierBadge external={r.external} />
                    </td>
                    <td className="px-3 py-2.5">
                      {r.level && !r.external ? (
                        <Badge variant="secondary" className="text-xs-plus">{r.level}</Badge>
                      ) : (
                        <span className="text-muted-foreground">—</span>
                      )}
                    </td>
                    <td className="px-3 py-2.5">{r.title || <span className="text-muted-foreground">—</span>}</td>
                    <td className="px-3 py-2.5">{r.department || <span className="text-muted-foreground">—</span>}</td>
                    <td className="px-3 py-2.5">
                      {r.accounts.length === 0 ? (
                        <Badge variant="outline" className="text-xs-plus border-amber-400 text-amber-600 dark:text-amber-400">
                          {t("people.noAccount")}
                        </Badge>
                      ) : (
                        <span className="flex flex-col gap-0.5">
                          {r.accounts.map((a) => (
                            <span key={a.id} className="text-xs">
                              {a.display_name || a.sender_id}
                              <span className="text-muted-foreground">
                                {" · "}
                                {a.channel_instance || a.channel_type}
                              </span>
                            </span>
                          ))}
                        </span>
                      )}
                    </td>
                    <td className="px-3 py-2.5 text-xs text-muted-foreground">
                      {r.lastSeen ? formatDate(r.lastSeen) : "—"}
                    </td>
                    <td className="px-3 py-2.5 text-muted-foreground">
                      <Pencil className="h-3.5 w-3.5" aria-label={t("person.edit")} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  );
}

/** Internal vs external, with the group an external person is filed under. */
export function TierBadge({ external }: { external: string }) {
  const { t } = useTranslation("contacts");
  if (!external) {
    return (
      <Badge
        variant="outline"
        className="text-xs-plus border-primary/30 bg-primary/10 text-primary dark:bg-primary/20 dark:text-primary-foreground"
      >
        {t("people.internal")}
      </Badge>
    );
  }
  return (
    <Badge variant="outline" className="text-xs-plus">
      {t("person.externalBadge", { group: t(`person.groups.${external}`, { defaultValue: external }) })}
    </Badge>
  );
}
