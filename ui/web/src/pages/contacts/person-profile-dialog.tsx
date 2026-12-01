import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { UserCog } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { toast } from "@/stores/use-toast-store";
import {
  EXTERNAL_GROUPS,
  PERSON_LEVEL_MAX_LENGTH,
  PERSON_LEVEL_PATTERN,
  personAttr,
  type TenantUserData,
} from "@/types/tenant";
import { usePersonProfile } from "./hooks/use-person-profile";

interface PersonProfileDialogProps {
  person: TenantUserData | null;
  /** Levels already used in this tenant, offered as suggestions. */
  knownLevels: string[];
  onOpenChange: (open: boolean) => void;
}

export function PersonProfileDialog({ person, knownLevels, onOpenChange }: PersonProfileDialogProps) {
  const { t } = useTranslation("contacts");
  const { updatePerson } = usePersonProfile();

  const [displayName, setDisplayName] = useState("");
  const [title, setTitle] = useState("");
  const [department, setDepartment] = useState("");
  const [level, setLevel] = useState("");
  const [external, setExternal] = useState("");
  const [submitting, setSubmitting] = useState(false);

  useEffect(() => {
    if (!person) return;
    setDisplayName(person.display_name ?? "");
    setTitle(personAttr(person, "title"));
    setDepartment(personAttr(person, "department"));
    setLevel(personAttr(person, "level"));
    setExternal(personAttr(person, "external"));
  }, [person]);

  const isExternal = external !== "";
  const groupOptions = (EXTERNAL_GROUPS as readonly string[]).includes(external) || !isExternal
    ? [...EXTERNAL_GROUPS]
    : [...EXTERNAL_GROUPS, external];
  // An external person carries no company rank.
  const levelValue = isExternal ? "" : level.trim();
  const levelValid = levelValue === "" || PERSON_LEVEL_PATTERN.test(levelValue);

  const handleSubmit = async () => {
    if (!person || !displayName.trim() || !levelValid) return;
    setSubmitting(true);
    try {
      await updatePerson(person.id, {
        display_name: displayName.trim(),
        title: title.trim(),
        department: department.trim(),
        level: levelValue,
        external,
      });
      toast.success(t("person.dialogTitle"), t("person.success"));
      onOpenChange(false);
    } catch (err) {
      toast.error(t("person.dialogTitle"), err instanceof Error ? err.message : t("person.error"));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Dialog open={!!person} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <UserCog className="h-4 w-4" />
            {t("person.dialogTitle")}
          </DialogTitle>
          <DialogDescription>{t("person.dialogDescription")}</DialogDescription>
        </DialogHeader>

        <div className="space-y-3 py-2">
          <div>
            <Label className="text-xs">{t("person.code")}</Label>
            <p className="mt-1 font-mono text-sm">{person?.user_id}</p>
            <p className="mt-1 text-xs text-muted-foreground">{t("person.codeHint")}</p>
          </div>
          <div>
            <Label htmlFor="person-display-name" className="text-xs">{t("person.displayName")}</Label>
            <Input
              id="person-display-name"
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
              maxLength={100}
              className="mt-1"
            />
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <Label htmlFor="person-title" className="text-xs">{t("person.title")}</Label>
              <Input
                id="person-title"
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                placeholder={t("person.titlePlaceholder")}
                maxLength={100}
                className="mt-1"
              />
            </div>
            <div>
              <Label htmlFor="person-department" className="text-xs">{t("person.department")}</Label>
              <Input
                id="person-department"
                value={department}
                onChange={(e) => setDepartment(e.target.value)}
                placeholder={t("person.departmentPlaceholder")}
                maxLength={100}
                className="mt-1"
              />
            </div>
          </div>
          <div>
            <Label htmlFor="person-kind" className="text-xs">{t("person.kind")}</Label>
            <select
              id="person-kind"
              value={external}
              onChange={(e) => setExternal(e.target.value)}
              className="mt-1 h-9 w-full rounded-md border border-input bg-background px-3 text-base md:text-sm"
            >
              <option value="">{t("person.kindInternal")}</option>
              {groupOptions.map((g) => (
                <option key={g} value={g}>
                  {t("person.kindExternal", { group: t(`person.groups.${g}`, { defaultValue: g }) })}
                </option>
              ))}
            </select>
            <p className="mt-1 text-xs text-muted-foreground">{t("person.kindHint")}</p>
          </div>
          {!isExternal && (
          <div>
            <Label htmlFor="person-level" className="text-xs">{t("person.level")}</Label>
            <Input
              id="person-level"
              value={level}
              onChange={(e) => setLevel(e.target.value.toLowerCase())}
              placeholder={t("person.levelPlaceholder")}
              maxLength={PERSON_LEVEL_MAX_LENGTH}
              list="person-level-suggestions"
              aria-invalid={!levelValid}
              autoCapitalize="none"
              spellCheck={false}
              className="mt-1 font-mono"
            />
            <datalist id="person-level-suggestions">
              {knownLevels.map((lv) => (
                <option key={lv} value={lv} />
              ))}
            </datalist>
            {!levelValid && <p className="mt-1 text-xs text-destructive">{t("person.levelInvalid")}</p>}
            <p className="mt-1 text-xs text-muted-foreground">{t("person.levelHint")}</p>
          </div>
          )}
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            {t("merge.cancel")}
          </Button>
          <Button onClick={handleSubmit} disabled={!displayName.trim() || !levelValid || submitting}>
            {t("person.save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
