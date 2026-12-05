import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { ExternalLink } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { useSetFbLink, type FbCustomer } from "./hooks/use-fb-customers";

/**
 * "Link Facebook" in the customer dialog. Meta's API only gives the page a
 * PSID, so staff paste the conversation's Business Suite link (or the
 * profile link) once; after that everyone gets a direct chat link.
 */
export function FbLinkSection({ pageId, c }: { pageId?: string; c: FbCustomer }) {
  const { t } = useTranslation("fb-customers");
  const [value, setValue] = useState(c.fb_link ?? "");
  const save = useSetFbLink(pageId, c.psid);

  // Follow the record when it loads or changes after a save.
  useEffect(() => {
    setValue(c.fb_link ?? "");
  }, [c.psid, c.fb_link]);

  const submit = (link: string) => {
    save.mutate(link.trim(), { onSuccess: (saved) => setValue(saved.fb_link ?? "") });
  };
  const errorText = save.error instanceof Error ? save.error.message : save.error ? String(save.error) : "";

  return (
    <section className="space-y-2 rounded-md border p-3">
      <h3 className="text-sm font-medium">{t("link.title")}</h3>
      <div className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
        {c.chat_url ? (
          <ExtLink href={c.chat_url}>{t("link.chat")}</ExtLink>
        ) : (
          c.inbox_url && (
            <span className="inline-flex flex-wrap items-center gap-1.5">
              <ExtLink href={c.inbox_url}>{t("link.inbox")}</ExtLink>
              <span className="text-xs text-muted-foreground">
                {t("link.searchName", { name: c.name || t("unknownName") })}
              </span>
            </span>
          )
        )}
        {c.profile_url && <ExtLink href={c.profile_url}>{t("link.profile")}</ExtLink>}
        {c.meta_link && <ExtLink href={c.meta_link}>{t("link.meta")}</ExtLink>}
      </div>
      <form
        className="flex flex-col gap-2 sm:flex-row"
        onSubmit={(e) => {
          e.preventDefault();
          submit(value);
        }}
      >
        <Input
          value={value}
          onChange={(e) => {
            setValue(e.target.value);
            if (save.isError) save.reset();
          }}
          placeholder={t("link.placeholder")}
          aria-label={t("link.title")}
          aria-invalid={!!errorText}
          className="text-base md:text-sm"
          inputMode="url"
          autoComplete="off"
        />
        <div className="flex gap-2">
          <Button type="submit" size="sm" disabled={save.isPending || !value.trim() || value.trim() === (c.fb_link ?? "")}>
            {t("link.save")}
          </Button>
          {c.fb_link && (
            <Button type="button" size="sm" variant="outline" disabled={save.isPending} onClick={() => submit("")}>
              {t("link.clear")}
            </Button>
          )}
        </div>
      </form>
      {errorText && <p className="text-xs text-destructive">{errorText}</p>}
      <p className="text-xs text-muted-foreground">{t("link.help")}</p>
    </section>
  );
}

function ExtLink({ href, children }: { href: string; children: React.ReactNode }) {
  return (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      className="inline-flex items-center gap-1 text-primary hover:underline"
    >
      <ExternalLink className="h-3.5 w-3.5" />
      {children}
    </a>
  );
}
