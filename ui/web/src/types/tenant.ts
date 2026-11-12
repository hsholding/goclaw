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

/** Reads a person attribute (title / department / level) from tenant user metadata. */
export function personAttr(user: TenantUserData, key: "title" | "department" | "level"): string {
  const v = user.metadata?.[key]
  return typeof v === "string" ? v : ""
}
