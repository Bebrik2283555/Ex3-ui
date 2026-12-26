import { useQuery } from '@tanstack/react-query';
import { z } from 'zod';

import { keys } from '@/api/queryKeys';
import { HttpUtil } from '@/utils';
import { parseMsg } from '@/utils/zodValidate';

const InboundSiteStatusSchema = z.object({
  domain: z.string(),
  theme: z.string(),
  certFile: z.string().optional(),
  keyFile: z.string().optional(),
  bindings: z
    .array(z.object({ id: z.number(), enabled: z.boolean() }))
    .nullish()
    .transform((v) => v ?? []),
});

export type InboundSiteStatus = z.infer<typeof InboundSiteStatusSchema>;

export function useInboundSiteStatus() {
  return useQuery({
    queryKey: keys.inbounds.siteStatus(),
    queryFn: async ({ signal }) => {
      const msg = await HttpUtil.get('/panel/api/inbounds/site/status', undefined, {
        silent: true,
        signal,
      });
      if (!msg.success) throw new Error(msg.msg);
      return parseMsg(msg, InboundSiteStatusSchema, 'inbounds/site/status', { strict: true }).obj;
    },
  });
}
