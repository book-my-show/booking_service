package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/book-my-show/commons"

	"github.com/book-my-show/booking_service/models"
	"github.com/gin-gonic/gin"
)

var db *sql.DB

func SetDB(database *sql.DB) {
	db = database
}

type PaymentResp struct {
	BookingId int    `json:booking_id`
	Status    string `json:status`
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
	bookingId, err := lockSeatForBooking(transaction, req)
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

	// call payment service to process payment asynchronously
	go processPayment(bookingId)

	// cache the booking id in redis with ttl of 10 minutes
	go func(bookingId int64) {
		conn := commons.NewRedisConnection()
		bId := fmt.Sprintf("%d-booking_id", bookingId)
		commons.SetKeyValue(context.Background(), conn, bId, "active", time.Minute*5)
	}(bookingId)
	c.JSON(http.StatusAccepted, gin.H{"message": "booking request accepted", "booking_id": bookingId})
}

func lockSeatForBooking(transaction *sql.Tx, req models.BookRequest) (int64, error) {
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

func processPayment(bookingId int64) {
	payload := map[string]interface{}{
		"booking_id": bookingId,
		"amount":     500,
	}
	body, _ := json.Marshal(payload)
	http.Post("http://localhost:8090/payments", "application/json", bytes.NewReader(body))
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

func CheckPaymentStatus() {
	log.Println("Starting Redis subscriber for payment status...")
	c := context.Background()
	conn := commons.NewRedisConnection()
	cmd := conn.ConfigSet(c, "notify-keyspace-events", "KEA")
	fmt.Println("Config Set Result:", cmd)
	pubSub := conn.PSubscribe(c, "__keyspace@0__:*")
	log.Println("Subscribed to Redis keyevent expired notifications...")

	for {
		msg, err := pubSub.ReceiveMessage(c)
		if err != nil {
			log.Printf("error receiving redis message: %v", err)
			continue
		}
		log.Printf("Received redis event: %s for key: %s", msg.Payload, msg.Channel)
		if strings.TrimSpace(msg.Payload) == "expired" && strings.Contains(msg.Channel, "-booking_id") {
			key := strings.Split(msg.Channel, ":")[1]
			bId := strings.Split(key, "-booking_id")[0]
			bookingId, _ := strconv.Atoi(bId)
			log.Printf("Processing payment status for booking id: %d", bookingId)
			// check payment status from payment service
			payload := map[string]interface{}{
				"booking_id": bookingId,
			}
			body, _ := json.Marshal(payload)
			paymentResp, err := http.Post("http://localhost:8090/payments/status", "application/json", bytes.NewReader(body))
			if err != nil {
				log.Printf("failed to get payment status for booking id %d: %v", bookingId, err)
			}
			paymentReq := PaymentResp{}
			err = json.NewDecoder(paymentResp.Body).Decode(&paymentReq)
			if err != nil {
				log.Printf("error decoding to req object %v", err)
			}
			log.Println("payment req", paymentReq)
			// if payment status against booking id is failed, unlock the seat
			if paymentReq.Status == "failed" {
				query := `UPDATE seats s
					JOIN bookings b
					ON s.seat_number = b.seat_number 
					AND s.theatre_id = b.theatre_id 
					AND s.show_time = b.show_time
					SET s.status = 'available'
					WHERE b.booking_id =?`
				_, err := db.Exec(query, bookingId)
				if err != nil {
					log.Printf("failed to release seat after payment failure. %v", err)
				}
				query = `delete from bookings where booking_id=?`
				_, err = db.Exec(query, bookingId)
				if err != nil {
					log.Printf("failed to delete booking after payment failure. %v", err)
				}
				log.Println("Released seat successfully...")
			}
		}
	}
}
