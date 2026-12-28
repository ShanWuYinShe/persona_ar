-- 与 MemoryManager.AddMemory 的去重语义一致：同一 user/persona/category/content 只保留一条。
-- content 不设长度上限，因此索引其 MD5 摘要，避免大文本触碰 btree 索引行大小限制。
CREATE UNIQUE INDEX IF NOT EXISTS memories_dedupe_uidx
ON memories (user_id, persona_id, category, md5(content));

-- 与 persona.NewUserState 的初始心情一致；旧测试库若已写入空默认值一并回填。
ALTER TABLE user_states ALTER COLUMN mood SET DEFAULT '好奇而轻快';
UPDATE user_states SET mood='好奇而轻快' WHERE mood='';
