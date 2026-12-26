// Text as compared when searching: "acucar" finds "Açúcar".
export const fold = (s: string) => s.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase()
