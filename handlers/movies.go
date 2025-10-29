package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"

	"bookmyshow.com/booking_service/models"
	"github.com/gin-gonic/gin"
)

var db *sql.DB

func SetDB(database *sql.DB) {
	db = database
}

func BookMovie(c *gin.Context) {
	req := models.BookRequest{}
	if err := c.ShouldBindJSON(&req); err != nil {
		fmt.Print(err)
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("invalid payload %v", err)})
		return
	}

	transaction, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to start transaction %v", err)})
		return
	}
	defer transaction.Rollback()

	// check if seat available
	// update the seats with status as booked to lock the row
	bookingId, err := lockSeatForBooking(transaction, req, c)
	if err != nil {
		log.Printf("failed to lock the seat: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("failed to lock the seat. %v", err)})
		return
	}

	err = transaction.Commit()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to commit transaction. %v", err)})
		return
	}

	// call payment service to process payment
	err = processPayment(bookingId, req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("%v", err)})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "Seat booked successfully"})
}

func lockSeatForBooking(transaction *sql.Tx, req models.BookRequest, c *gin.Context) (int64, error) {
	query := `update seats set status='booked' where theatre_id=(select id from theatres where theatre_name= ?) and seat_number=? and show_time=? and status='available'`
	res, err := transaction.Exec(query, req.TheatreName, req.SeatNo, req.ShowTime)
	if err != nil {
		return 0, err
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if rowsAffected == 0 {
		return 0, fmt.Errorf("seat already booked")
	}
	query = `INSERT INTO bookings (seat_number, theatre_id, movie_id, show_time, booked_by, status)
    VALUES (?, (SELECT id FROM theatres WHERE theatre_name = ?), (SELECT id FROM movies WHERE title = ?), ?, (SELECT id FROM users WHERE username = ?), ?)`
	res, err = transaction.Exec(query, req.SeatNo, req.TheatreName, req.Movie, req.ShowTime, req.User, "booked")
	if err != nil {
		return 0, err
	}
	bookingId, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return bookingId, nil
}

func processPayment(bookingId int64, req models.BookRequest) error {
	payload := map[string]interface{}{
		"booking_id": bookingId,
		"amount":     500,
	}
	body, _ := json.Marshal(payload)
	paymentResp, err := http.Post("http://localhost:8090/payments", "application/json", bytes.NewReader(body))
	fmt.Println("Payment response:", paymentResp)
	if err != nil {
		return err
	}
	defer paymentResp.Body.Close()
	if paymentResp.StatusCode != http.StatusOK {
		// if payment fails, return error and unlock the seat
		query := `delete from bookings where booking_id=?`
		_, err := db.Exec(query, bookingId)
		if err != nil {
			return fmt.Errorf("failed to delete booking after payment failure. %v", err)
		}
		query = `update seats set status='available' where theatre_id=(select id from theatres where theatre_name= ?) and seat_number=? and show_time=?`
		_, err = db.Exec(query, req.TheatreName, req.SeatNo, req.ShowTime)
		if err != nil {
			return fmt.Errorf("failed to unlock seat after payment failure. %v", err)
		}
		return fmt.Errorf("payment processing failed")
	}
	return nil
}

func TotalAvailableSeats(c *gin.Context) {
	req := models.BookRequest{}
	if err := c.ShouldBindJSON(&req); err != nil {
		fmt.Print(err)
		c.JSON(http.StatusBadRequest, fmt.Errorf("invalid payload %v", err))
		return
	}

	query := `select count(*) as total_available_seats from seats where status= 'available' and theatre_id=(select id from theatres where theatre_name=?) and show_time=?`
	row, err := db.Query(query, req.TheatreName, req.ShowTime)
	if err != nil {
		c.JSON(http.StatusInternalServerError, fmt.Errorf("database query failed: %v", err))
		return
	}
	var count int
	for row.Next() {
		err = row.Scan(&count)
		if err != nil {
			c.JSON(http.StatusInternalServerError, fmt.Errorf("row scan failed: %v", err))
			return
		}
	}

	c.JSON(http.StatusOK, gin.H{"available_seats": count})
}
