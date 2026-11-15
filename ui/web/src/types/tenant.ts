export interface TenantMembership {
  id: string
  name: string
  slug: string
  role: string
  status: string
}

export interface TenantData {
  id: string
  name: string
  slug: string
  status: string
  settings?: Record<string, unknown>
  created_at: string
  updated_at: string
}

export interface TenantUserData {
  id: string
  tenant_id: string
  user_id: string
  display_name?: string
  role: string
  metadata?: Record<string, unknown>
  created_at: string
  updated_at: string
}

/**
 * Shape of a person level: a lowercase slug such as "owner", "ceo", "quan-ly".
 * The scale is the tenant's own (see internal/store/verified_person.go).
 */
export const PERSON_LEVEL_PATTERN = /^[a-z0-9]+([-_][a-z0-9]+)*$/
export const PERSON_LEVEL_MAX_LENGTH = 32

/**
 * Groups offered for people outside the organisation. The group is a label
 * only: every external person gets the same rules.
 */
export const EXTERNAL_GROUPS = ["ban-be", "doi-tac", "cong-dong", "gia-dinh"] as const

/**
 * Reads a person attribute from tenant user metadata. "external" holds the
 * group of somebody outside the organisation; empty means an internal person.
 */
export function personAttr(user: TenantUserData, key: "title" | "department" | "level" | "external"): string {
  const v = user.metadata?.[key]
  return typeof v === "string" ? v : ""
}
