-- Volta da 0027. Apaga a configuração e a situação dos envios (só PMO_ENV=test); os alertas ficam.
DROP TABLE pmo.mail_deliveries;
DROP TABLE pmo.mail_settings;
DROP FUNCTION pmo.mail_settings_reset_test();
