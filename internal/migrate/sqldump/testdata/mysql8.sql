-- MySQL dump 10.13  Distrib 8.0.36, for Linux (x86_64)
--
-- Host: localhost    Database: anna_shop
-- ------------------------------------------------------
-- Server version	8.0.36

/*!40101 SET @OLD_CHARACTER_SET_CLIENT=@@CHARACTER_SET_CLIENT */;
/*!50503 SET NAMES utf8mb4 */;
/*!40014 SET @OLD_FOREIGN_KEY_CHECKS=@@FOREIGN_KEY_CHECKS, FOREIGN_KEY_CHECKS=0 */;
SET @MYSQLDUMP_TEMP_LOG_BIN = @@SESSION.SQL_LOG_BIN;
SET @@SESSION.SQL_LOG_BIN= 0;

--
-- GTID state at the beginning of the backup 
--

SET @@GLOBAL.GTID_PURGED=/*!80000 '+'*/ 'c1c6c2ee-aaaa-11ee-8f5c-0242ac110002:1-5,
d1c6c2ee-aaaa-11ee-8f5c-0242ac110002:1-9';

CREATE DATABASE /*!32312 IF NOT EXISTS*/ `anna_shop` /*!40100 DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci */ /*!80016 DEFAULT ENCRYPTION='N' */;

USE `anna_shop`;

--
-- Table structure for table `orders`
--

DROP TABLE IF EXISTS `orders`;
/*!40101 SET @saved_cs_client     = @@character_set_client */;
/*!50503 SET character_set_client = utf8mb4 */;
CREATE TABLE `orders` (
  `id` int NOT NULL AUTO_INCREMENT,
  `definer` varchar(50) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_as_cs NOT NULL,
  `note` text COLLATE utf8mb4_de_pb_0900_ai_ci,
  `extra` json DEFAULT NULL,
  `total` decimal(10,2) DEFAULT '0.00',
  `hidden` int DEFAULT NULL /*!80023 INVISIBLE */,
  `code` varchar(9) DEFAULT (upper(_utf8mb4'a')),
  PRIMARY KEY (`id`)
) ENGINE=InnoDB AUTO_INCREMENT=4 DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci /*!80016 DEFAULT ENCRYPTION='N' */;
/*!40101 SET character_set_client = @saved_cs_client */;

--
-- Dumping data for table `orders`
--

LOCK TABLES `orders` WRITE;
/*!40000 ALTER TABLE `orders` DISABLE KEYS */;
INSERT INTO `orders` (`id`, `definer`, `note`, `extra`, `total`, `hidden`, `code`) VALUES (1,'it''s; COLLATE utf8mb4_0900_ai_ci','a\'b\\','{\"a\": \"x;y\"}',1.50,7,'A'),(2,'CREATE DEFINER=`root`@`localhost` VIEW','-- no comment\n/* nor this */ # nor this',NULL,-3.00,NULL,'B'),(3,'USE `x`;','\\',NULL,0.00,NULL,'C');
/*!40000 ALTER TABLE `orders` ENABLE KEYS */;
UNLOCK TABLES;
/*!50003 SET @saved_cs_client      = @@character_set_client */ ;
/*!50003 SET collation_connection  = utf8mb4_0900_ai_ci */ ;
/*!50003 SET @saved_sql_mode       = @@sql_mode */ ;
/*!50003 SET sql_mode              = 'ONLY_FULL_GROUP_BY,STRICT_TRANS_TABLES,NO_ENGINE_SUBSTITUTION' */ ;
DELIMITER ;;
/*!50003 CREATE*/ /*!50017 DEFINER=`root`@`localhost`*/ /*!50003 TRIGGER `stamp` BEFORE INSERT ON `orders` FOR EACH ROW BEGIN
  IF NEW.definer = 'x;y' THEN SET NEW.note = 'z'; END IF; -- it's the end
  SET NEW.total = NEW.total + 0;
END */;;
DELIMITER ;
/*!50003 SET sql_mode              = @saved_sql_mode */ ;

--
-- Dumping routines for database 'anna_shop'
--
DELIMITER ;;
CREATE DEFINER='anna_app'@'%' PROCEDURE `clean`(IN days INT)
    SQL SECURITY DEFINER
BEGIN
  DELETE FROM orders WHERE definer = CONCAT(days, '') COLLATE utf8mb4_0900_ai_ci;
END ;;
CREATE DEFINER = CURRENT_USER() FUNCTION `one`() RETURNS int DETERMINISTIC
RETURN 1 ;;
DELIMITER ;

--
-- Final view structure for view `paid`
--

/*!50001 DROP VIEW IF EXISTS `paid`*/;
/*!50001 CREATE ALGORITHM=UNDEFINED */
/*!50013 DEFINER=`root`@`localhost` SQL SECURITY DEFINER */
/*!50001 VIEW `paid` AS select `orders`.`id` AS `id`,(`orders`.`definer` collate utf8mb4_0900_ai_ci) AS `n` from `orders` where (`orders`.`total` > 0) */;
SET @@SESSION.SQL_LOG_BIN = @MYSQLDUMP_TEMP_LOG_BIN;
/*!40101 SET CHARACTER_SET_CLIENT=@OLD_CHARACTER_SET_CLIENT */;

-- Dump completed on 2026-12-27  3:15:01
