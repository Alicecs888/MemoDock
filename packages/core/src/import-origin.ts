// 只接受本机解析器设置的标记，避免把外部JSON里的同名字段当作来源凭据。
export const trustedImportOrigin = Symbol('importOrigin');
