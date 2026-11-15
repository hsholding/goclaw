import { useTranslation } from "react-i18next";
import { Link2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Pagination } from "@/components/shared/pagination";
import { formatDate } from "@/lib/format";
import type { ChannelContact } from "@/types/contact";
import { personAttr, type TenantUserData } from "@/types/tenant";
import { TierBadge } from "./people-table";

interface ContactsTableProps {
  contacts: ChannelContact[];
  selectedIds: Set<string>;
  total: number;
  page: number;
  pageSize: number;
  totalPages: number;
  /** Tenant users keyed by row ID, to show the person a merged contact links to. */
  people: Map<string, TenantUserData>;
  onEditPerson: (person: TenantUserData) => void;
  onToggleSelect: (id: string) => void;
  onToggleSelectAll: () => void;
  onPageChange: (page: number) => void;
  onPageSizeChange: (size: number) => void;
}

export function ContactsTable({
  contacts,
  selectedIds,
  total,
  page,
  pageSize,
  totalPages,
  people,
  onEditPerson,
  onToggleSelect,
  onToggleSelectAll,
  onPageChange,
  onPageSizeChange,
}: ContactsTableProps) {
  const { t } = useTranslation("contacts");

  return (
    <div className="rounded-md border overflow-x-auto">
      <table className="w-full min-w-[900px] text-sm">
        <thead>
          <tr className="border-b bg-muted/50">
            <th className="w-10 px-3 py-2.5">
              <input
                type="checkbox"
                checked={contacts.length > 0 && selectedIds.size === contacts.length}
                onChange={onToggleSelectAll}
                className="accent-primary h-4 w-4 cursor-pointer"
              />
            </th>
            <th className="px-3 py-2.5 text-left font-medium text-xs uppercase tracking-wide text-muted-foreground">{t("columns.name")}</th>
            <th className="px-3 py-2.5 text-left font-medium text-xs uppercase tracking-wide text-muted-foreground">{t("columns.peerKind")}</th>
            <th className="px-3 py-2.5 text-left font-medium text-xs uppercase tracking-wide text-muted-foreground">{t("columns.person")}</th>
            <th className="px-3 py-2.5 text-left font-medium text-xs uppercase tracking-wide text-muted-foreground">{t("columns.tier")}</th>
            <th className="px-3 py-2.5 text-left font-medium text-xs uppercase tracking-wide text-muted-foreground">{t("columns.channelType")}</th>
            <th className="px-3 py-2.5 text-left font-medium text-xs uppercase tracking-wide text-muted-foreground">{t("columns.lastSeen")}</th>
            <th className="px-3 py-2.5 text-left font-medium text-xs uppercase tracking-wide text-muted-foreground">{t("columns.senderId")}</th>
          </tr>
        </thead>
        <tbody>
          {contacts.map((c) => (
            <tr
              key={c.id}
              className={`border-b last:border-0 transition-colors cursor-pointer ${
                selectedIds.has(c.id) ? "bg-primary/5" : "hover:bg-muted/20"
              }`}
              onClick={() => onToggleSelect(c.id)}
            >
              <td className="px-3 py-2.5" onClick={(e) => e.stopPropagation()}>
                <input
                  type="checkbox"
                  checked={selectedIds.has(c.id)}
                  onChange={() => onToggleSelect(c.id)}
                  className="accent-primary h-4 w-4 cursor-pointer"
                />
              </td>
              <td className="px-3 py-2.5">
                <span className="flex items-center gap-1.5">
                  {c.display_name || <span className="text-muted-foreground">—</span>}
                  {c.merged_id && (
                    <span title={t("columns.merged")}>
                      <Link2 className="h-3 w-3 text-blue-500 shrink-0" />
                    </span>
                  )}
                </span>
                {c.username && <span className="block text-xs text-muted-foreground">@{c.username}</span>}
              </td>
              <td className="px-3 py-2.5">
                <Badge
                  variant={c.contact_type === "user" ? "outline" : c.contact_type === "topic" ? "outline" : "secondary"}
                  className={
                    c.contact_type === "user"
                      ? "text-xs-plus bg-primary/10 text-primary border-primary/30 dark:bg-primary/20 dark:text-primary-foreground dark:border-primary/40"
                      : "text-xs-plus"
                  }
                >
                  {c.contact_type === "user" ? t("types.user") : c.contact_type === "topic" ? t("types.topic", "Topic") : t("types.group")}
                </Badge>
              </td>
              <td className="px-3 py-2.5" onClick={(e) => e.stopPropagation()}>
                <PersonCell person={c.merged_id ? people.get(c.merged_id) : undefined} onEdit={onEditPerson} />
              </td>
              <td className="px-3 py-2.5">
                <AccountTier contact={c} person={c.merged_id ? people.get(c.merged_id) : undefined} />
              </td>
              <td className="px-3 py-2.5">
                <Badge variant="outline" className="text-xs-plus">{c.channel_type}</Badge>
                {c.channel_instance && (
                  <span className="mt-0.5 block text-xs text-muted-foreground">{c.channel_instance}</span>
                )}
              </td>
              <td className="px-3 py-2.5 text-muted-foreground text-xs">
                {formatDate(c.last_seen_at)}
              </td>
              <td className="max-w-[180px] px-3 py-2.5 font-mono text-xs text-muted-foreground">
                <span className="block truncate" title={c.sender_id}>
                  {c.sender_id}
                  {c.thread_id && <span>:topic:{c.thread_id}</span>}
                </span>
                {typeof c.metadata?.zalo_global_id === "string" && (
                  <span
                    className="block truncate"
                    title={`${t("identity.globalIdHint")}\n${c.metadata.zalo_global_id}`}
                  >
                    {t("identity.globalId")}: {c.metadata.zalo_global_id}
                  </span>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>

      <Pagination
        page={page}
        pageSize={pageSize}
        total={total}
        totalPages={totalPages}
        onPageChange={onPageChange}
        onPageSizeChange={onPageSizeChange}
      />
    </div>
  );
}

function PersonCell({
  person,
  onEdit,
}: {
  person: TenantUserData | undefined;
  onEdit: (person: TenantUserData) => void;
}) {
  const { t } = useTranslation("contacts");
  if (!person) return <span className="text-muted-foreground">—</span>;

  const level = personAttr(person, "external") ? "" : personAttr(person, "level");
  const detail = [personAttr(person, "title"), personAttr(person, "department")].filter(Boolean).join(" · ");

  return (
    <button
      type="button"
      onClick={() => onEdit(person)}
      title={t("person.edit")}
      className="group flex min-h-11 flex-col items-start justify-center rounded-md text-left sm:min-h-0 hover:underline"
    >
      <span className="flex items-center gap-1.5">
        <span className="font-mono text-xs">{person.user_id}</span>
        {person.display_name && <span>{person.display_name}</span>}
        {level && (
          <Badge variant="secondary" className="text-xs-plus">
            {level}
          </Badge>
        )}
      </span>
      {detail && <span className="text-xs text-muted-foreground">{detail}</span>}
    </button>
  );
}

/** Which side of the organisation an account belongs to, or that nobody has linked it yet. */
function AccountTier({ contact, person }: { contact: ChannelContact; person: TenantUserData | undefined }) {
  const { t } = useTranslation("contacts");
  if (contact.contact_type !== "user") return <span className="text-muted-foreground">—</span>;
  if (!person) {
    return (
      <Badge variant="outline" className="text-xs-plus border-amber-400 text-amber-600 dark:text-amber-400">
        {t("people.notLinked")}
      </Badge>
    );
  }
  return <TierBadge external={personAttr(person, "external")} />;
}
