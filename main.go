package main

import (
	"database/sql"
	"fmt"
	"log"

	"github.com/book-my-show/booking_service/handlers"

	"github.com/gin-gonic/gin"
	_ "github.com/go-sql-driver/mysql"
)

func main() {
	dsn := "root:password@tcp(localhost:3306)/book_my_show"

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		log.Fatalf("Error opening DB: %v", err)
	}
	if err := db.Ping(); err != nil {
		log.Fatalf("Cannot connect to DB: %v", err)
	}
	fmt.Println("Connected to MySQL database successfully!")
	defer db.Close()
	handlers.SetDB(db)
	go handlers.CheckPaymentStatus()
	router := gin.Default()
	router.POST("/movies", handlers.BookMovie)
	router.GET("/movies/total_available_seats", handlers.TotalAvailableSeats)
	router.Run(":8080")

}
