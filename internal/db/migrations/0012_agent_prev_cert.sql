-- Certificate renewal keeps the previous serial accepted until the new certificate is first used,
-- so an agent whose renewal answer was lost (it still holds only the old certificate) is not locked out.

ALTER TABLE agents ADD COLUMN prev_cert_serial TEXT;
