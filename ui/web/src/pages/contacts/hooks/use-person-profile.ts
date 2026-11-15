import { useCallback } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useHttp } from "@/hooks/use-ws";
import { queryKeys } from "@/lib/query-keys";
import type { TenantUserData } from "@/types/tenant";

/** Body of PATCH /v1/tenant-users/{id}. Omitted = unchanged, "" = clear. */
export interface PersonProfileUpdate {
  display_name?: string;
  title?: string;
  department?: string;
  /** Lowercase slug on the tenant's own scale; "" clears it. */
  level?: string;
  /** Group of a person outside the organisation; "" makes them internal. */
  external?: string;
}

export function usePersonProfile() {
  const http = useHttp();
  const queryClient = useQueryClient();

  const updatePerson = useCallback(
    async (tenantUserId: string, body: PersonProfileUpdate) => {
      const res = await http.patch<TenantUserData>(`/v1/tenant-users/${tenantUserId}`, body);
      await queryClient.invalidateQueries({ queryKey: queryKeys.tenantUsers.all });
      return res;
    },
    [http, queryClient],
  );

  return { updatePerson };
}
